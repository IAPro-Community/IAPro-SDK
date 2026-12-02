package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

type sessionFixtureStore struct {
	mu    sync.Mutex
	grant DeviceGrant
	fail  bool
}

func (s *sessionFixtureStore) Active(ctx context.Context, hostID, deviceID string) (DeviceGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.grant.HostID != hostID || s.grant.DeviceID != deviceID || s.grant.RevokedAt != 0 {
		return DeviceGrant{}, ErrDeviceGrant
	}
	return s.grant, nil
}

func (s *sessionFixtureStore) Revoke(ctx context.Context, hostID, deviceID string, now time.Time) (DeviceGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail || ctx.Err() != nil || s.grant.HostID != hostID || s.grant.DeviceID != deviceID {
		return DeviceGrant{}, ErrDeviceGrant
	}
	if s.grant.RevokedAt == 0 {
		s.grant.RevokedAt = now.Unix()
	}
	return s.grant, nil
}

type gateFixture struct {
	gate      *SessionGate
	store     *sessionFixtureStore
	hostKey   ed25519.PublicKey
	deviceKey ed25519.PrivateKey
	endpoint  Endpoint
	binding   ChannelContext
}

func newGateFixture(t *testing.T) gateFixture {
	t.Helper()
	hostPub, hostPriv := tlsFixtureKey(t)
	devicePub, devicePriv := tlsFixtureKey(t)
	now := time.Now()
	endpoint, err := SignEndpoint(hostPriv, "https://fixture.trycloudflare.com", 1, now, MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	_, hash, err := NewRegistryToken()
	if err != nil {
		t.Fatal(err)
	}
	grant, err := NewDeviceGrant(endpoint.HostID, devicePub, hash, "read", "Fixture", now)
	if err != nil {
		t.Fatal(err)
	}
	store := &sessionFixtureStore{grant: grant}
	gate, err := NewSessionGate(&HostIdentity{key: hostPriv}, store, "https://connect.example.org", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	nonce, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := NewPeerContext(endpoint, hostPub, devicePub, gate.audience, PeerResume, nonce, now)
	if err != nil {
		t.Fatal(err)
	}
	return gateFixture{gate, store, hostPub, devicePriv, endpoint, ChannelContext{PeerContext: peer, Scope: grant.Scope}}
}

func (f gateFixture) connect(t *testing.T) *RemoteSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	a, b := net.Pipe()
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	type result struct {
		session *RemoteSession
		err     error
	}
	resultCh := make(chan result, 1)
	go func() {
		s, err := f.gate.AcceptResume(ctx, a, f.binding)
		resultCh <- result{s, err}
	}()
	conn, err := DialPeerTLS(ctx, b, f.deviceKey, f.hostKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := BindPeerTLS(ctx, conn, f.endpoint, f.hostKey, f.deviceKey.Public().(ed25519.PublicKey), f.binding, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	r := <-resultCh
	if r.err != nil || r.session == nil {
		t.Fatalf("admission failed: %v", r.err)
	}
	return r.session
}

func TestSessionGateRevokesAllChannels(t *testing.T) {
	f := newGateFixture(t)
	first, second := f.connect(t), f.connect(t)
	calls := 0
	effect := func(_ context.Context, grant DeviceGrant) error {
		if grant.Scope != "read" {
			t.Fatal("unexpected grant scope")
		}
		calls++
		return nil
	}
	if err := first.WithAuthorized(context.Background(), effect); err != nil {
		t.Fatal(err)
	}
	revoked, err := f.gate.Revoke(context.Background(), f.binding.DeviceID)
	if err != nil || revoked.RevokedAt == 0 {
		t.Fatal("revocation not persisted")
	}
	for _, s := range []*RemoteSession{first, second} {
		if s.Context().Err() == nil || !errors.Is(s.WithAuthorized(context.Background(), effect), ErrRemoteAdmission) {
			t.Fatal("revoked session retained access")
		}
	}
	if calls != 1 {
		t.Fatal("effect executed after revocation")
	}
	a, b := net.Pipe()
	defer b.Close()
	if _, err := f.gate.AcceptResume(context.Background(), a, f.binding); !errors.Is(err, ErrRemoteAdmission) {
		t.Fatal("revoked device readmitted")
	}
}

func TestSessionGateRejectsUntrustedScopeAndPairPurpose(t *testing.T) {
	f := newGateFixture(t)
	for _, change := range []func(*ChannelContext){
		func(c *ChannelContext) { c.Scope = "full" },
		func(c *ChannelContext) { c.Purpose = PeerPair },
		func(c *ChannelContext) { c.Audience = "https://other.example.org" },
		func(c *ChannelContext) { c.Sequence++ },
	} {
		offered := f.binding
		change(&offered)
		a, b := net.Pipe()
		_, err := f.gate.AcceptResume(context.Background(), a, offered)
		_ = b.Close()
		if !errors.Is(err, ErrRemoteAdmission) {
			t.Fatal("untrusted context admitted")
		}
	}
}

func TestSessionGateAmbiguousRevocationFailsClosed(t *testing.T) {
	f := newGateFixture(t)
	s := f.connect(t)
	f.store.mu.Lock()
	f.store.fail = true
	f.store.mu.Unlock()
	if _, err := f.gate.Revoke(context.Background(), f.binding.DeviceID); !errors.Is(err, ErrRemoteAdmission) {
		t.Fatal("ambiguous revocation reported success")
	}
	if s.Context().Err() == nil {
		t.Fatal("session survived ambiguous revocation")
	}
	a, b := net.Pipe()
	defer b.Close()
	if _, err := f.gate.AcceptResume(context.Background(), a, f.binding); !errors.Is(err, ErrRemoteAdmission) {
		t.Fatal("failed gate reopened")
	}
}

func TestSessionGateRevokesDuringHandshake(t *testing.T) {
	f := newGateFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	result := make(chan error, 1)
	go func() {
		_, err := f.gate.AcceptResume(ctx, a, f.binding)
		result <- err
	}()
	// No client TLS handshake is started. Wait until the host reserves its slot.
	deadline := time.Now().Add(time.Second)
	for {
		f.gate.mu.Lock()
		pending := len(f.gate.pending)
		f.gate.mu.Unlock()
		if pending == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pending admission not registered")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := f.gate.Revoke(ctx, f.binding.DeviceID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, ErrRemoteAdmission) {
			t.Fatal("pending revoked channel admitted")
		}
	case <-ctx.Done():
		t.Fatal("pending handshake was not interrupted")
	}
}
