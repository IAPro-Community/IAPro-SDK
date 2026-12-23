package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net"
	"sync"
	"time"
)

const (
	MaxLiveRemoteChannels = 64
	remoteSessionTTL      = 30 * time.Minute
	remoteEffectTimeout   = 5 * time.Second
)

var ErrRemoteAdmission = errors.New("remote channel not authorized")

// SessionGrantStore is implemented by SQLiteDeviceGrants. The host must use
// one SessionGate as the exclusive admission/revocation boundary for a tunnel
// generation. Do not mutate grants through another path during its lifetime.
type SessionGrantStore interface {
	Active(context.Context, string, string) (DeviceGrant, error)
	Revoke(context.Context, string, string, time.Time) (DeviceGrant, error)
}

type pendingChannel struct {
	deviceID string
	offerID  string
	stream   net.Conn
	cancel   context.CancelFunc
}

// SessionGate owns a single host/tunnel generation. It never provisions an
// identity, grants a role, starts a tunnel or creates a bearer token.
// The host must Close it before changing or restarting the tunnel, even
// when the next generation uses the same URL. Pairing channels are restricted to enrollment.
type SessionGate struct {
	mu       sync.Mutex
	identity *HostIdentity
	hostKey  ed25519.PublicKey
	store    SessionGrantStore
	audience string
	endpoint Endpoint
	pending  map[*pendingChannel]struct{}
	sessions map[*RemoteSession]struct{}
	offers   map[string]pairingOfferState
	closed   bool
	// changed wakes the discovery reconciler after a local grant change, so a
	// freshly approved device does not wait for the periodic cycle.
	changed chan struct{}
}

func (g *SessionGate) notifyChanged() {
	select {
	case g.changed <- struct{}{}:
	default:
	}
}

func NewSessionGate(identity *HostIdentity, store SessionGrantStore, audience string, endpoint Endpoint) (*SessionGate, error) {
	if identity == nil || len(identity.key) != ed25519.PrivateKeySize || store == nil ||
		len(audience) > 261 || !peerAudience.MatchString(audience) {
		return nil, ErrRemoteAdmission
	}
	key := identity.key.Public().(ed25519.PublicKey)
	if VerifyEndpoint(endpoint, key, time.Now()) != nil {
		return nil, ErrRemoteAdmission
	}
	return &SessionGate{identity: identity, hostKey: key, store: store, audience: audience,
		endpoint: endpoint, pending: make(map[*pendingChannel]struct{}), sessions: make(map[*RemoteSession]struct{}), offers: make(map[string]pairingOfferState),
		changed: make(chan struct{}, 1)}, nil
}

// RefreshEndpoint advances discovery within the SAME live tunnel generation.
// Existing authenticated channels need not reconnect for a routine refresh.
// In-flight admission against the previous record must retry. For a tunnel
// replacement Close the old gate; do not use this method to switch ownership.
func (g *SessionGate) RefreshEndpoint(endpoint Endpoint) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || endpoint.URL != g.endpoint.URL || endpoint.Sequence <= g.endpoint.Sequence ||
		VerifyEndpoint(endpoint, g.hostKey, time.Now()) != nil {
		return ErrRemoteAdmission
	}
	g.endpoint = endpoint
	clear(g.offers)
	for p := range g.pending {
		if p.offerID != "" {
			p.cancel()
			_ = p.stream.Close()
		}
	}
	return nil
}

func (g *SessionGate) active(ctx context.Context, deviceID string) (DeviceGrant, ed25519.PublicKey, error) {
	if ctx.Err() != nil || !validHostID(deviceID) {
		return DeviceGrant{}, nil, ErrRemoteAdmission
	}
	grant, err := g.store.Active(ctx, g.endpoint.HostID, deviceID)
	if err != nil || grant.validate() != nil || grant.RevokedAt != 0 ||
		grant.HostID != g.endpoint.HostID || grant.DeviceID != deviceID {
		return DeviceGrant{}, nil, ErrRemoteAdmission
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(grant.PublicKey)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return DeviceGrant{}, nil, ErrRemoteAdmission
	}
	return grant, ed25519.PublicKey(raw), nil
}

// AcceptResume takes ownership of the stream. The offered context is untrusted
// selection metadata; the gate reconstructs it from the current signed
// endpoint, trusted audience and active grant. No grant lookup creates access.
// The caller must already enforce outer Origin, request limits and a bounded
// pre-handshake selector. ctx covers the entire connection lifetime.
// The stream may only carry the restricted admission protocol until success.
func (g *SessionGate) AcceptResume(ctx context.Context, stream net.Conn, offered ChannelContext) (*RemoteSession, error) {
	if stream == nil {
		return nil, ErrRemoteAdmission
	}
	ok := false
	defer func() {
		if !ok {
			_ = stream.Close()
		}
	}()
	if ctx == nil || ctx.Err() != nil || offered.Purpose != PeerResume {
		return nil, ErrRemoteAdmission
	}
	handshake, cancel := context.WithTimeout(ctx, 2*peerTLSHandshakeTimeout)
	defer cancel()
	g.mu.Lock()
	if g.closed || len(g.pending)+len(g.sessions) >= MaxLiveRemoteChannels {
		g.mu.Unlock()
		return nil, ErrRemoteAdmission
	}
	record := g.endpoint
	grant, deviceKey, err := g.active(handshake, offered.DeviceID)
	expected, contextErr := NewPeerContext(record, g.hostKey, deviceKey, g.audience, PeerResume, offered.ClientNonce, time.Now())
	if err != nil || contextErr != nil || expected != offered.PeerContext || grant.Scope != offered.Scope {
		g.mu.Unlock()
		return nil, ErrRemoteAdmission
	}
	pending := &pendingChannel{deviceID: grant.DeviceID, stream: stream, cancel: cancel}
	g.pending[pending] = struct{}{}
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.pending, pending)
		g.mu.Unlock()
	}()
	conn, err := g.identity.AcceptPeerTLS(handshake, stream, deviceKey)
	if err != nil || BindPeerTLS(handshake, conn, record, g.hostKey, deviceKey, offered, true, time.Now()) != nil {
		return nil, ErrRemoteAdmission
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	current, _, err := g.active(handshake, grant.DeviceID)
	if g.closed || handshake.Err() != nil || err != nil || current != grant ||
		g.endpoint != record || VerifyEndpoint(record, g.hostKey, time.Now()) != nil {
		return nil, ErrRemoteAdmission
	}
	lifetime, end := context.WithTimeout(ctx, remoteSessionTTL)
	if lifetime.Err() != nil {
		end()
		return nil, ErrRemoteAdmission
	}
	session := &RemoteSession{gate: g, grant: grant, stream: stream, channel: conn, ctx: lifetime, cancel: end}
	delete(g.pending, pending)
	g.sessions[session] = struct{}{}
	session.stop = context.AfterFunc(lifetime, func() { session.Close() })
	ok = true
	return session, nil
}

// RemoteSession is an in-process connection handle, not a serializable
// credential. The trusted adapter alone owns the authenticated channel.
// Every privileged effect must pass through WithAuthorized; reading a request
// from the channel does not authorize it.
type RemoteSession struct {
	gate    *SessionGate
	grant   DeviceGrant
	stream  net.Conn
	channel net.Conn
	ctx     context.Context
	cancel  context.CancelFunc
	stop    func() bool
}

func (s *RemoteSession) Context() context.Context { return s.ctx }
func (s *RemoteSession) Channel() net.Conn        { return s.channel }

// WithAuthorized serializes a SHORT host-owned authorization/commit effect
// with admission and revocation. The callback receives the immutable grant;
// the product must enforce its operation-specific scope and idempotency.
// Never do network I/O, wait for user interaction, or call back into the gate
// inside this callback. Long-running work needs a separate host fencing
// design; context cancellation alone does not undo an already committed effect.
func (s *RemoteSession) WithAuthorized(ctx context.Context, effect func(context.Context, DeviceGrant) error) error {
	if ctx == nil || effect == nil || ctx.Err() != nil {
		return ErrRemoteAdmission
	}
	g := s.gate
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.sessions[s]; !exists || g.closed || s.ctx.Err() != nil || ctx.Err() != nil {
		return ErrRemoteAdmission
	}
	run, cancel := context.WithTimeout(ctx, remoteEffectTimeout)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	grant, _, err := g.active(run, s.grant.DeviceID)
	if err != nil || grant != s.grant || s.ctx.Err() != nil || run.Err() != nil ||
		VerifyEndpoint(g.endpoint, g.hostKey, time.Now()) != nil {
		g.closeSession(s)
		return ErrRemoteAdmission
	}
	return effect(run, grant)
}

func (g *SessionGate) closeSession(s *RemoteSession) {
	delete(g.sessions, s)
	if s.stop != nil {
		s.stop()
	}
	s.cancel()
	_ = s.stream.Close()
}

func (s *RemoteSession) Close() {
	g := s.gate
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.sessions[s]; exists {
		g.closeSession(s)
	}
}

// Revoke closes all matching in-flight and admitted channels and persists the
// local tombstone under the same lock. Only return success after persistence.
// If persistence is ambiguous, close the entire gate. The host must reconcile
// durable state before constructing a replacement gate. Registry propagation
// uses the existing durable revocation outbox, not this local operation.
func (g *SessionGate) Revoke(ctx context.Context, deviceID string) (DeviceGrant, error) {
	if ctx == nil || !validHostID(deviceID) {
		return DeviceGrant{}, ErrRemoteAdmission
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return DeviceGrant{}, ErrRemoteAdmission
	}
	for p := range g.pending {
		if p.deviceID == deviceID {
			p.cancel()
			_ = p.stream.Close()
		}
	}
	for s := range g.sessions {
		if s.grant.DeviceID == deviceID {
			g.closeSession(s)
		}
	}
	run, cancel := context.WithTimeout(ctx, remoteEffectTimeout)
	defer cancel()
	grant, err := g.store.Revoke(run, g.endpoint.HostID, deviceID, time.Now())
	if err != nil || grant.validate() != nil || grant.HostID != g.endpoint.HostID ||
		grant.DeviceID != deviceID || grant.RevokedAt <= 0 {
		g.closeLocked()
		return DeviceGrant{}, ErrRemoteAdmission
	}
	g.notifyChanged()
	return grant, nil
}

func (g *SessionGate) closeLocked() {
	g.closed = true
	clear(g.offers)
	for p := range g.pending {
		p.cancel()
		_ = p.stream.Close()
	}
	for s := range g.sessions {
		g.closeSession(s)
	}
}

func (g *SessionGate) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closeLocked()
}
