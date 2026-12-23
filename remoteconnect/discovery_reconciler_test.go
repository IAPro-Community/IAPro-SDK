package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"sync"
	"testing"
	"time"
)

type reconcileFixture struct {
	sessionFixtureStore
	pending []DeviceGrant
	acked   int
}

func (s *reconcileFixture) PendingRegistryRevocations(context.Context, string) ([]DeviceGrant, error) {
	return append([]DeviceGrant(nil), s.pending...), nil
}

func (s *reconcileFixture) AcknowledgeRegistryRevocation(_ context.Context, hostID, deviceID, hash string) error {
	if len(s.pending) == 0 || s.pending[0].HostID != hostID ||
		s.pending[0].DeviceID != deviceID || s.pending[0].ReaderHash != hash {
		return ErrDeviceGrant
	}
	s.pending = s.pending[1:]
	s.acked++
	return nil
}

func (s *reconcileFixture) ActiveDiscoveryPage(_ context.Context, hostID, after string, _ int) ([]DeviceGrant, error) {
	if s.grant.HostID == hostID && s.grant.DeviceID > after && s.grant.RevokedAt == 0 {
		return []DeviceGrant{s.grant}, nil
	}
	return nil, nil
}

func TestDiscoveryReconcilerRevocationBeforeAllow(t *testing.T) {
	f := newGateFixture(t)
	key, _ := tlsFixtureKey(t)
	_, hash, err := NewRegistryToken()
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := NewDeviceGrant(f.endpoint.HostID, key, hash, "read", "Revoked", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	revoked.RevokedAt = time.Now().Unix()
	store := &reconcileFixture{pending: []DeviceGrant{revoked}}
	store.grant = f.store.grant
	f.gate.store = store
	var actions []string
	registry := discoveryRegistryFunc(func(_ context.Context, g RegistryGrant, _ ed25519.PublicKey, _ string) error {
		actions = append(actions, g.Action)
		return nil
	})
	r, err := NewDiscoveryReconciler(f.gate, registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(actions) != 2 || actions[0] != GrantRevoke || actions[1] != GrantAllow || store.acked != 1 {
		t.Fatal("revocation not prioritized")
	}
	if err := r.Step(context.Background()); err != nil || len(actions) != 2 {
		t.Fatal("confirmed grant generated repeated registry write")
	}
	// Restart safely retries the same local active grant.
	restarted, err := NewDiscoveryReconciler(f.gate, registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.Step(context.Background()); err != nil || len(actions) != 3 || actions[2] != GrantAllow {
		t.Fatal("restart did not reconcile durable state")
	}
}

func TestDiscoveryReconcilerSingleFlightAndCancellation(t *testing.T) {
	f := newGateFixture(t)
	store := &reconcileFixture{}
	store.grant = f.store.grant
	f.gate.store = store
	started := make(chan struct{})
	var once sync.Once
	registry := discoveryRegistryFunc(func(ctx context.Context, _ RegistryGrant, _ ed25519.PublicKey, _ string) error {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return ctx.Err()
	})
	r, err := NewDiscoveryReconciler(f.gate, registry)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("worker not started")
	}
	if err := r.Step(ctx); err == nil {
		t.Fatal("overlapping reconciliation accepted")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}

// A device approved while the worker sleeps must become discoverable at once,
// not at the next periodic cycle.
func TestDiscoveryReconcilerWakesOnGrantChange(t *testing.T) {
	f := newGateFixture(t)
	grant := f.store.grant
	store := &reconcileFixture{}
	f.gate.store = store
	allowed := make(chan string, 1)
	registry := discoveryRegistryFunc(func(_ context.Context, g RegistryGrant, _ ed25519.PublicKey, _ string) error {
		allowed <- g.Action
		return nil
	})
	r, err := NewDiscoveryReconciler(f.gate, registry)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.scan(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	store.grant = grant
	f.gate.notifyChanged()
	f.gate.notifyChanged()
	go func() { done <- r.Run(ctx) }()
	select {
	case action := <-allowed:
		if action != GrantAllow {
			t.Fatalf("unexpected action %s", action)
		}
	case <-ctx.Done():
		t.Fatal("approved device was not synchronized")
	}
	cancel()
	<-done
}
