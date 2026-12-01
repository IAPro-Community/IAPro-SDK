package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type memoryVault struct {
	payload []byte
	err     error
}

func (m *memoryVault) Load(context.Context) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.payload == nil {
		return nil, ErrIdentityMissing
	}
	return append([]byte(nil), m.payload...), nil
}

func (m *memoryVault) Create(_ context.Context, payload []byte) error {
	if m.err != nil {
		return m.err
	}
	if m.payload != nil {
		return ErrIdentityExists
	}
	m.payload = append([]byte(nil), payload...)
	return nil
}

func TestIdentityVault(t *testing.T) {
	ctx := context.Background()
	vault := &memoryVault{}
	if _, err := LoadIdentity(ctx, vault); !errors.Is(err, ErrIdentityMissing) {
		t.Fatal("loading missing identity must not silently provision")
	}
	first, err := ProvisionIdentity(ctx, vault)
	if err != nil {
		t.Fatal(err)
	}
	public, err := first.Enrollment()
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadIdentity(ctx, vault)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := loaded.Enrollment()
	if err != nil || reloaded != public {
		t.Fatal("identity changed after reload")
	}
	if first.publisherToken() != loaded.publisherToken() || public.PublisherHash == first.publisherToken() {
		t.Fatal("invalid persisted publisher credential")
	}
	if _, err := ProvisionIdentity(ctx, vault); !errors.Is(err, ErrIdentityExists) {
		t.Fatal("identity was overwritten")
	}
	if _, err := json.Marshal(first); err == nil {
		t.Fatal("identity was serialized")
	}
	if strings.Contains(fmt.Sprintf("%#v %v", first, first), first.publisherToken()) {
		t.Fatal("identity formatter leaked credential")
	}
	vault.err = errors.New("internal store diagnostic")
	if _, err := LoadIdentity(ctx, vault); !errors.Is(err, ErrIdentityVault) {
		t.Fatal("store error treated as missing")
	}
	vault.err = nil
	vault.payload[0] = 0
	if _, err := LoadIdentity(ctx, vault); !errors.Is(err, ErrIdentityVault) {
		t.Fatal("corrupt identity accepted")
	}
}

type revocationFixture struct {
	grant DeviceGrant
	ack   bool
	fail  bool
}

func (r *revocationFixture) PendingRegistryRevocations(_ context.Context, host string) ([]DeviceGrant, error) {
	if host != r.grant.HostID {
		return nil, ErrDeviceGrant
	}
	if r.ack {
		return nil, nil
	}
	return []DeviceGrant{r.grant}, nil
}

func (r *revocationFixture) AcknowledgeRegistryRevocation(_ context.Context, host, device, digest string) error {
	if host != r.grant.HostID || device != r.grant.DeviceID || digest != r.grant.ReaderHash {
		return ErrDeviceGrant
	}
	r.ack = true
	return nil
}

func (r *revocationFixture) ChangeGrant(_ context.Context, g RegistryGrant, key ed25519.PublicKey, token string) error {
	if g.Action != GrantRevoke || g.ReaderHash != r.grant.ReaderHash || !validRegistryToken(token) ||
		VerifyRegistryGrant(g, key, time.Now()) != nil || r.fail {
		return errors.New("registry failure")
	}
	return nil
}

func TestSyncRevocations(t *testing.T) {
	ctx := context.Background()
	h, err := ProvisionIdentity(ctx, &memoryVault{})
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := h.Enrollment()
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := NewRegistryToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	grant, err := NewDeviceGrant(enrollment.HostID, pub, digest, "viewer", "Phone", now)
	if err != nil {
		t.Fatal(err)
	}
	grant.RevokedAt = now.Unix()
	r := &revocationFixture{grant: grant, fail: true}
	if n, err := h.SyncRevocations(ctx, r, r, 1); n != 0 || err == nil || r.ack {
		t.Fatal("failed registry operation was acknowledged")
	}
	r.fail = false
	if n, err := h.SyncRevocations(ctx, r, r, 1); n != 1 || err != nil || !r.ack {
		t.Fatalf("revocation retry failed: %v", err)
	}
	if n, err := h.SyncRevocations(ctx, r, r, 1); n != 0 || err != nil {
		t.Fatal("acknowledged operation was retried")
	}
}
