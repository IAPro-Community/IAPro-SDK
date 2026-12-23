package remoteconnect

import (
	"context"
	"sync/atomic"
	"time"
)

const (
	discoveryBatch    = 8
	discoveryInterval = 5 * time.Minute
	// discoveryRetry follows a failed cycle. It stays far below the registry
	// rate limit while keeping a new device from waiting a full interval.
	discoveryRetry = 30 * time.Second
)

// DiscoveryLedger is a read/revocation port over the existing durable grants.
// No raw credential or separate database is needed.
type DiscoveryLedger interface {
	RevocationOutbox
	ActiveDiscoveryPage(context.Context, string, string, int) ([]DeviceGrant, error)
}

// DiscoveryReconciler retries signed registry operations from durable local
// state. It never starts a tunnel or restores a locally revoked device.
// One instance per gate; the host explicitly starts Run, and cancels it
// before replacing the gate. No automatic goroutine on construction.
type DiscoveryReconciler struct {
	gate      *SessionGate
	ledger    DiscoveryLedger
	registry  GrantRegistry
	busy      atomic.Bool
	cursor    string
	confirmed map[string]struct{}
}

func NewDiscoveryReconciler(gate *SessionGate, registry GrantRegistry) (*DiscoveryReconciler, error) {
	if gate == nil || registry == nil {
		return nil, ErrDeviceGrant
	}
	ledger, ok := gate.store.(DiscoveryLedger)
	if !ok {
		return nil, ErrDeviceGrant
	}
	return &DiscoveryReconciler{gate: gate, ledger: ledger, registry: registry, confirmed: make(map[string]struct{})}, nil
}

// Step processes revocations FIRST, then at most eight active grants. The
// cursor is deliberately in memory; restart repeats safe signed allows.
// A failing allow advances the cursor so one device cannot starve the rest.
// Successful allows are remembered for this gate lifetime to avoid repeated
// registry writes. Restart reconciles again; local grants cap this cache.
// No confirmation is inferred from a failed/ambiguous network response.
func (r *DiscoveryReconciler) Step(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || !r.busy.CompareAndSwap(false, true) {
		return ErrDeviceGrant
	}
	defer r.busy.Store(false)
	return r.step(ctx)
}

func (r *DiscoveryReconciler) step(ctx context.Context) error {
	g := r.gate
	g.mu.Lock()
	closed := g.closed
	hostID := g.endpoint.HostID
	g.mu.Unlock()
	if closed {
		return ErrDeviceGrant
	}
	run, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := g.identity.SyncRevocations(run, r.ledger, r.registry, discoveryBatch); err != nil {
		return err
	}
	// Do not send allows while any revocation is still pending.
	pending, err := r.ledger.PendingRegistryRevocations(run, hostID)
	if err != nil {
		return ErrDeviceGrant
	}
	if len(pending) != 0 {
		return nil
	}
	page, err := r.ledger.ActiveDiscoveryPage(run, hostID, r.cursor, discoveryBatch)
	if err != nil || len(page) > discoveryBatch {
		return ErrDeviceGrant
	}
	var failed bool
	for _, grant := range page {
		if run.Err() != nil || grant.HostID != hostID || grant.validate() != nil ||
			grant.RevokedAt != 0 || grant.DeviceID <= r.cursor {
			return ErrDeviceGrant
		}
		r.cursor = grant.DeviceID
		if _, ok := r.confirmed[grant.DeviceID]; ok {
			continue
		}
		if err := g.SyncDeviceDiscovery(run, r.registry, grant.DeviceID); err != nil {
			failed = true
		} else {
			r.confirmed[grant.DeviceID] = struct{}{}
		}
	}
	if len(page) < discoveryBatch {
		r.cursor = ""
	}
	if failed {
		return ErrDeviceGrant
	}
	return nil
}

// Run is a blocking, explicitly started loop. It uses bounded periodic
// retries, with no overlapping cycles and no tight loop on failures. A local
// grant change starts a full scan immediately.
// Cancellation is owned by the host. A closed gate stops reconciliation.
func (r *DiscoveryReconciler) Run(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || !r.busy.CompareAndSwap(false, true) {
		return ErrDeviceGrant
	}
	defer r.busy.Store(false)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.gate.mu.Lock()
		closed := r.gate.closed
		r.gate.mu.Unlock()
		if closed {
			return ErrDeviceGrant
		}
		wait := discoveryInterval
		if err := r.scan(ctx); err != nil {
			wait = discoveryRetry
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-r.gate.changed:
			timer.Stop()
			r.cursor = ""
		case <-timer.C:
		}
	}
}

// scan runs one step and, while grants remain unconfirmed on later pages,
// continues to the end of the ledger. Bounded by the local grant cap.
func (r *DiscoveryReconciler) scan(ctx context.Context) error {
	var failed error
	for range MaxDeviceGrants/discoveryBatch + 1 {
		if err := r.step(ctx); err != nil {
			failed = err
		}
		if r.cursor == "" || ctx.Err() != nil {
			break
		}
	}
	return failed
}

var _ DiscoveryLedger = (*SQLiteDeviceGrants)(nil)
