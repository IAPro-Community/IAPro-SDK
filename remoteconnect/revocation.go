package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"errors"
	"time"
)

// GrantRegistry is the discovery-only authorization boundary.
type GrantRegistry interface {
	ChangeGrant(context.Context, RegistryGrant, ed25519.PublicKey, string) error
}

// RevocationOutbox is implemented by SQLiteDeviceGrants.
type RevocationOutbox interface {
	PendingRegistryRevocations(context.Context, string) ([]DeviceGrant, error)
	AcknowledgeRegistryRevocation(context.Context, string, string, string) error
}

func (h *HostIdentity) changeGrant(ctx context.Context, registry GrantRegistry, readerHash, action string) error {
	grant, err := SignRegistryGrant(h.key, readerHash, action, time.Now())
	if err != nil {
		return err
	}
	if err := registry.ChangeGrant(ctx, grant, h.key.Public().(ed25519.PublicKey), h.publisherToken()); err != nil {
		return errors.New("registry grant operation failed")
	}
	return nil
}

// SyncRevocations retries at most limit pending local revocations. It never
// restores an authorization, acknowledges only confirmed registry revocation,
// and returns a count without revealing credentials or device metadata.
// The host owns scheduling, single-worker ownership, backoff and cancellation.
func (h *HostIdentity) SyncRevocations(ctx context.Context, outbox RevocationOutbox, registry GrantRegistry, limit int) (int, error) {
	if h == nil || outbox == nil || registry == nil || limit < 1 || limit > MaxDeviceGrants {
		return 0, ErrDeviceGrant
	}
	enrollment, err := h.Enrollment()
	if err != nil {
		return 0, err
	}
	grants, err := outbox.PendingRegistryRevocations(ctx, enrollment.HostID)
	if err != nil {
		return 0, ErrDeviceGrant
	}
	confirmed := 0
	for i, g := range grants {
		if i >= limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return confirmed, err
		}
		if g.HostID != enrollment.HostID || g.RevokedAt <= 0 || g.RegistryRevoked || g.validate() != nil {
			return confirmed, ErrDeviceGrant
		}
		if err := h.changeGrant(ctx, registry, g.ReaderHash, GrantRevoke); err != nil {
			return confirmed, err
		}
		if err := outbox.AcknowledgeRegistryRevocation(ctx, g.HostID, g.DeviceID, g.ReaderHash); err != nil {
			return confirmed, ErrDeviceGrant
		}
		confirmed++
	}
	return confirmed, nil
}

var _ RevocationOutbox = (*SQLiteDeviceGrants)(nil)
var _ GrantRegistry = (*RegistryClient)(nil)
