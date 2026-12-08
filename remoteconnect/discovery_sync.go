package remoteconnect

import (
	"context"
	"time"
)

// SyncDeviceDiscovery retries the discovery allow for an independently
// approved and durably stored device. The ledger itself is the retry source;
// the caller must supply a locally known device ID, never remote input.
// There is no new enrollment or session admission. The registry must retain
// permanent revoke tombstones so a delayed allow cannot undo a revoke.
func (g *SessionGate) SyncDeviceDiscovery(ctx context.Context, registry GrantRegistry, deviceID string) error {
	if g == nil || ctx == nil || ctx.Err() != nil || registry == nil {
		return ErrDeviceGrant
	}
	run, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return ErrDeviceGrant
	}
	grant, _, err := g.active(run, deviceID)
	g.mu.Unlock()
	if err != nil {
		return ErrDeviceGrant
	}
	// No network call under the admission/revocation mutex. Revocation may
	// proceed immediately; its durable outbox eventually applies the tombstone.
	if err := g.identity.ChangeDiscoveryGrant(run, registry, grant.ReaderHash, GrantAllow); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || run.Err() != nil {
		return ErrDeviceGrant
	}
	current, _, err := g.active(run, deviceID)
	if err != nil || current != grant {
		return ErrDeviceGrant
	}
	return nil
}
