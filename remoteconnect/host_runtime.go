package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"sync"
	"time"
)

// HostRegistry is the shared presence and discovery control plane. All
// product effects remain on the authenticated inner channel.
type HostRegistry interface {
	PresenceRegistry
	GrantRegistry
}

type HostLedger interface {
	PairingGrantStore
	DiscoveryLedger
}

// HostRuntime composes the canonical SDK primitives for one installation.
// Construction never starts a tunnel, provisions a key, or publishes presence.
// The product supplies explicit owner approval and its typed operation router.
type HostRuntime struct {
	identity *HostIdentity
	ledger   HostLedger
	registry HostRegistry
	sequence SequenceAllocator
	audience string
	upgrade  BinaryUpgrade
	router   *OperationRouter
	approve  OwnerPairingApproval

	runMu   sync.Mutex
	mu      sync.Mutex
	current *hostGeneration
	blocked bool
}

type hostGeneration struct {
	ctx     context.Context
	cancel  context.CancelFunc
	address string
	gate    *SessionGate
	handler http.Handler
	done    chan struct{}
	// Global per-generation burst bound, in addition to SDK upgrade slots.
	window time.Time
	count  int
}

func NewHostRuntime(identity *HostIdentity, ledger HostLedger, registry HostRegistry, sequence SequenceAllocator, audience string, upgrade BinaryUpgrade, router *OperationRouter, approve OwnerPairingApproval) (*HostRuntime, error) {
	if identity == nil || ledger == nil || registry == nil || sequence == nil ||
		!peerAudience.MatchString(audience) || len(audience) > 261 || upgrade == nil || router == nil || approve == nil {
		return nil, ErrRemoteAdmission
	}
	if _, err := identity.Enrollment(); err != nil {
		return nil, err
	}
	return &HostRuntime{identity: identity, ledger: ledger, registry: registry,
		sequence: sequence, audience: audience, upgrade: upgrade, router: router, approve: approve}, nil
}

// The registry wrapper installs exactly the signed record accepted by the
// registry. It does not allocate a second sequence or sign a different record.
type hostPresence struct {
	host *HostRuntime
	gen  *hostGeneration
}

func (p hostPresence) Publish(ctx context.Context, record Endpoint, key ed25519.PublicKey, token string) error {
	if err := p.host.registry.Publish(ctx, record, key, token); err != nil {
		return err
	}
	return p.host.install(p.gen, record)
}

func (p hostPresence) Withdraw(ctx context.Context, record Withdrawal, key ed25519.PublicKey, token string) error {
	return p.host.registry.Withdraw(ctx, record, key, token)
}

func (h *HostRuntime) install(gen *hostGeneration, record Endpoint) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.blocked || h.current != gen || gen.ctx.Err() != nil || gen.address != record.URL {
		return ErrRemoteAdmission
	}
	if gen.gate != nil {
		if err := gen.gate.RefreshEndpoint(record); err != nil {
			gen.gate.Close()
			gen.handler = nil
			h.blocked = true
			gen.cancel()
			return err
		}
		return nil
	}
	gate, err := NewSessionGate(h.identity, h.ledger, h.audience, record)
	if err != nil {
		return err
	}
	handler, err := gate.PairingAndResumeHandler(h.upgrade, h.router.Serve, h.approve)
	if err != nil {
		gate.Close()
		return err
	}
	reconciler, err := NewDiscoveryReconciler(gate, h.registry)
	if err != nil {
		gate.Close()
		return err
	}
	gen.gate, gen.handler, gen.done = gate, handler, make(chan struct{})
	go func() {
		defer close(gen.done)
		_ = reconciler.Run(gen.ctx)
	}()
	return nil
}

// Run matches the existing presence publisher lifecycle. A replacement may
// start only after this call returns, including withdrawal and reconciliation
// shutdown. The owning product must cancel and deactivate on tunnel stop.
func (h *HostRuntime) Run(ctx context.Context, address string, observe func(error)) error {
	if h == nil || ctx == nil || ctx.Err() != nil || ValidateQuickTunnelURL(address) != nil ||
		!h.runMu.TryLock() {
		return ErrRemoteAdmission
	}
	defer h.runMu.Unlock()
	h.mu.Lock()
	if h.blocked || ctx.Err() != nil {
		h.mu.Unlock()
		return ErrRemoteAdmission
	}
	run, cancel := context.WithCancel(ctx)
	gen := &hostGeneration{ctx: run, cancel: cancel, address: address}
	h.current = gen
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.deactivateLocked(gen)
		done := gen.done
		if h.current == gen {
			h.current = nil
		}
		h.mu.Unlock()
		if done != nil {
			<-done
		}
	}()
	stop := context.AfterFunc(run, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.deactivateLocked(gen)
	})
	defer stop()
	publisher, err := h.identity.Publisher(hostPresence{host: h, gen: gen}, h.sequence)
	if err != nil {
		return err
	}
	return publisher.Run(run, address, observe)
}

func (h *HostRuntime) deactivateLocked(gen *hostGeneration) {
	if gen == nil || h.current != gen {
		return
	}
	gen.cancel()
	gen.handler = nil
	if gen.gate != nil {
		gen.gate.Close()
	}
}

// Deactivate synchronously closes the admission boundary, without waiting for
// network withdrawal. The owner separately waits for Run to return.
func (h *HostRuntime) Deactivate() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.deactivateLocked(h.current)
}

// ServeHTTP is only the canonical stream; no generic HTTP forwarding.
func (h *HostRuntime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	h.mu.Lock()
	gen := h.current
	if h.blocked || gen == nil || gen.ctx.Err() != nil || gen.handler == nil {
		h.mu.Unlock()
		http.Error(w, "remote connection unavailable", http.StatusServiceUnavailable)
		return
	}
	now := time.Now()
	if gen.window.IsZero() || now.Sub(gen.window) >= time.Minute {
		gen.window, gen.count = now, 0
	}
	if gen.count >= 60 {
		h.mu.Unlock()
		http.Error(w, "remote connection unavailable", http.StatusTooManyRequests)
		return
	}
	gen.count++
	handler := gen.handler
	h.mu.Unlock()
	handler.ServeHTTP(w, r)
}

// IssuePairingOffer and Revoke are local-owner operations. The host product
// must independently enforce owner authentication and consent.
func (h *HostRuntime) IssuePairingOffer(scope string) (PairingOffer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.blocked || h.current == nil || h.current.ctx.Err() != nil || h.current.handler == nil {
		return PairingOffer{}, ErrPairing
	}
	return h.current.gate.IssuePairingOffer(scope)
}

func (h *HostRuntime) Revoke(ctx context.Context, deviceID string) (DeviceGrant, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx == nil || ctx.Err() != nil || !validHostID(deviceID) || h.blocked {
		return DeviceGrant{}, ErrDeviceGrant
	}
	var grant DeviceGrant
	var err error
	if h.current != nil && h.current.gate != nil && h.current.ctx.Err() == nil && h.current.handler != nil {
		// All live grant mutations pass through the gate.
		grant, err = h.current.gate.Revoke(ctx, deviceID)
	} else {
		// Admission is inactive. The lifecycle mutex prevents a new gate
		// from installing until the durable offline revocation finishes.
		public, enrollmentErr := h.identity.Enrollment()
		if enrollmentErr != nil {
			return DeviceGrant{}, enrollmentErr
		}
		run, cancel := context.WithTimeout(ctx, remoteEffectTimeout)
		defer cancel()
		grant, err = h.ledger.Revoke(run, public.HostID, deviceID, time.Now())
	}
	if err != nil {
		// Ambiguous durable state cannot silently reopen on refresh/restart
		// of this runtime instance. The product must reconcile before rebuilding.
		h.blocked = true
		h.deactivateLocked(h.current)
		return DeviceGrant{}, errors.Join(ErrDeviceGrant, err)
	}
	return grant, nil
}

// CancelPairingOffer is an authenticated local-owner operation. It also
// interrupts a pending comparison without waiting for the UI callback.
func (h *HostRuntime) CancelPairingOffer(id string) error {
	if !validRegistryToken(id) {
		return ErrPairing
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.blocked || h.current == nil || h.current.ctx.Err() != nil || h.current.handler == nil {
		return ErrPairing
	}
	h.current.gate.CancelPairingOffer(id)
	return nil
}

// OwnerDevice is an owner-facing projection; discovery digests, public keys
// and protocol identifiers not required by the UI never leave the ledger.
type OwnerDevice struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Scope     string `json:"scope"`
	CreatedAt int64  `json:"created_at"`
}

// OwnerDevices reads the canonical ledger, including while offline. There
// is no second device database, session cookie or cached authorization.
func (h *HostRuntime) OwnerDevices(ctx context.Context) ([]OwnerDevice, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, ErrDeviceGrant
	}
	public, err := h.identity.Enrollment()
	if err != nil {
		return nil, err
	}
	devices := make([]OwnerDevice, 0)
	cursor := ""
	for {
		page, err := h.ledger.ActiveDiscoveryPage(ctx, public.HostID, cursor, discoveryBatch)
		if err != nil || len(page) > discoveryBatch {
			return nil, ErrDeviceGrant
		}
		for _, grant := range page {
			if grant.validate() != nil || grant.HostID != public.HostID || grant.RevokedAt != 0 ||
				grant.DeviceID <= cursor || len(devices) >= MaxDeviceGrants {
				return nil, ErrDeviceGrant
			}
			devices = append(devices, OwnerDevice{ID: grant.DeviceID, Label: grant.Label, Scope: grant.Scope, CreatedAt: grant.CreatedAt})
			cursor = grant.DeviceID
		}
		if len(page) < discoveryBatch {
			return devices, nil
		}
	}
}

// OwnerPairingReady reports whether a new local-owner offer is presently
// possible. A successful discovery publication is not a connected device.
func (h *HostRuntime) OwnerPairingReady() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.blocked || h.current == nil || h.current.ctx.Err() != nil || h.current.handler == nil {
		return false
	}
	g := h.current.gate
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.closed && VerifyEndpoint(g.endpoint, g.hostKey, time.Now()) == nil
}
