package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"
)

type discoveryRegistryFunc func(context.Context, RegistryGrant, ed25519.PublicKey, string) error

func (f discoveryRegistryFunc) ChangeGrant(ctx context.Context, grant RegistryGrant, key ed25519.PublicKey, token string) error {
	return f(ctx, grant, key, token)
}

func TestSyncDeviceDiscoveryUsesOnlyActiveLedger(t *testing.T) {
	f := newGateFixture(t)
	calls := 0
	registry := discoveryRegistryFunc(func(_ context.Context, grant RegistryGrant, key ed25519.PublicKey, _ string) error {
		calls++
		if grant.Action != GrantAllow || grant.ReaderHash != f.store.grant.ReaderHash ||
			grant.HostID != f.endpoint.HostID || VerifyRegistryGrant(grant, key, time.Now()) != nil {
			t.Fatal("invalid signed discovery grant")
		}
		return nil
	})
	for i := 0; i < 2; i++ {
		if err := f.gate.SyncDeviceDiscovery(context.Background(), registry, f.binding.DeviceID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.gate.Revoke(context.Background(), f.binding.DeviceID); err != nil {
		t.Fatal(err)
	}
	if err := f.gate.SyncDeviceDiscovery(context.Background(), registry, f.binding.DeviceID); err == nil || calls != 2 {
		t.Fatal("revoked grant synchronized")
	}
}

func TestSyncDeviceDiscoveryConcurrentRevocation(t *testing.T) {
	f := newGateFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started, finish := make(chan struct{}), make(chan struct{})
	registry := discoveryRegistryFunc(func(ctx context.Context, _ RegistryGrant, _ ed25519.PublicKey, _ string) error {
		close(started)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-finish:
			return nil
		}
	})
	done := make(chan error, 1)
	go func() { done <- f.gate.SyncDeviceDiscovery(ctx, registry, f.binding.DeviceID) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("registry call not started")
	}
	revoked := make(chan error, 1)
	go func() {
		_, err := f.gate.Revoke(ctx, f.binding.DeviceID)
		revoked <- err
	}()
	select {
	case err := <-revoked:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("registry network call blocked local revocation")
	}
	close(finish)
	if err := <-done; !errors.Is(err, ErrDeviceGrant) {
		t.Fatal("concurrent revocation reported synchronized")
	}
}
