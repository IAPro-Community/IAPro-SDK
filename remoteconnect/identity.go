package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
)

var (
	ErrIdentityMissing = errors.New("remote identity not provisioned")
	ErrIdentityExists  = errors.New("remote identity already provisioned")
	ErrIdentityVault   = errors.New("remote identity vault unavailable or invalid")
)

const identityPayloadSize = 1 + ed25519.SeedSize + 32

// IdentityVault is implemented by the host's OS-protected credential store.
// Create must be atomic, create-only, and durable before success. Load returns a caller-owned copy that may be cleared. Create must not
// retain the supplied buffer. Load must distinguish absence from a locked store, denial, I/O error or corruption.
// Never implement this port with plaintext SQLite, environment variables or logs.
type IdentityVault interface {
	Load(ctx context.Context) ([]byte, error)
	Create(ctx context.Context, payload []byte) error
}

// HostIdentity contains secret material; only PublicEnrollment may be sent to
// the provisioning authority. String and GoString intentionally redact it.
type HostIdentity struct {
	key   ed25519.PrivateKey
	token [32]byte
}

func (HostIdentity) String() string     { return "remoteconnect.HostIdentity[redacted]" }
func (h HostIdentity) GoString() string { return h.String() }

// PublicEnrollment includes the publisher credential digest, not the raw token.
type PublicEnrollment struct {
	HostID        string `json:"host_id"`
	PublicKey     string `json:"public_key"`
	PublisherHash string `json:"publisher_hash"`
}

func (h *HostIdentity) Enrollment() (PublicEnrollment, error) {
	if h == nil || len(h.key) != ed25519.PrivateKeySize {
		return PublicEnrollment{}, ErrIdentity
	}
	pub := h.key.Public().(ed25519.PublicKey)
	id, err := HostID(pub)
	if err != nil {
		return PublicEnrollment{}, err
	}
	digest := sha256.Sum256(h.token[:])
	return PublicEnrollment{
		HostID:        id,
		PublicKey:     base64.RawURLEncoding.EncodeToString(pub),
		PublisherHash: base64.RawURLEncoding.EncodeToString(digest[:]),
	}, nil
}

func decodeIdentity(payload []byte) (*HostIdentity, error) {
	if len(payload) != identityPayloadSize || payload[0] != Version {
		return nil, ErrIdentityVault
	}
	h := &HostIdentity{key: ed25519.NewKeyFromSeed(payload[1 : 1+ed25519.SeedSize])}
	copy(h.token[:], payload[1+ed25519.SeedSize:])
	return h, nil
}

// LoadIdentity never creates or rotates credentials on missing data or errors.
// The host must treat vault loss as explicit recovery, not silent enrollment.
func LoadIdentity(ctx context.Context, vault IdentityVault) (*HostIdentity, error) {
	if vault == nil {
		return nil, ErrIdentityVault
	}
	payload, err := vault.Load(ctx)
	if err != nil {
		if errors.Is(err, ErrIdentityMissing) {
			return nil, ErrIdentityMissing
		}
		return nil, ErrIdentityVault
	}
	defer clear(payload)
	return decodeIdentity(payload)
}

// ProvisionIdentity is an explicit local-owner operation, separate from load.
// On ambiguous creation failure, reconcile by loading the vault; never return
// or register an identity whose durability has not been confirmed.
func ProvisionIdentity(ctx context.Context, vault IdentityVault) (*HostIdentity, error) {
	if vault == nil {
		return nil, ErrIdentityVault
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload := make([]byte, identityPayloadSize)
	defer clear(payload)
	payload[0] = Version
	if _, err := rand.Read(payload[1:]); err != nil {
		return nil, ErrIdentityVault
	}
	if err := vault.Create(ctx, payload); err != nil {
		if errors.Is(err, ErrIdentityExists) {
			return nil, ErrIdentityExists
		}
		return nil, ErrIdentityVault
	}
	return decodeIdentity(payload)
}

// Publisher constructs the shared presence loop without exposing the private
// key or publisher bearer to the consumer.
func (h *HostIdentity) Publisher(registry PresenceRegistry, store SequenceAllocator) (*Publisher, error) {
	if h == nil {
		return nil, ErrIdentity
	}
	return NewPublisher(registry, store, h.key, h.publisherToken())
}

func (h *HostIdentity) publisherToken() string {
	return base64.RawURLEncoding.EncodeToString(h.token[:])
}

// ChangeDiscoveryGrant signs and submits a reader grant using the enrolled
// host. The caller must already have approved and persisted the local grant,
// or performed the local revocation; this method cannot grant product access.
func (h *HostIdentity) ChangeDiscoveryGrant(ctx context.Context, registry GrantRegistry, readerHash, action string) error {
	if h == nil || registry == nil || len(h.key) != ed25519.PrivateKeySize {
		return ErrIdentity
	}
	return h.changeGrant(ctx, registry, readerHash, action)
}

// CheckEnrollment confirms that the trusted Registry recognizes this
// installation and publisher credential. It makes no presence or grant changes.
// The caller must use an operator-approved Registry origin.
func (h *HostIdentity) CheckEnrollment(ctx context.Context, registry *RegistryClient) error {
	enrollment, err := h.Enrollment()
	if err != nil {
		return err
	}
	if registry == nil {
		return ErrIdentityVault
	}
	resp, err := registry.request(ctx, "GET", "/v1/enrollment/"+enrollment.HostID, h.publisherToken(), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		return fmt.Errorf("registry enrollment status %d", resp.StatusCode)
	}
	return nil
}

// MarshalJSON rejects attempts to accidentally serialize secret identities.
func (HostIdentity) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("remote identity is not JSON serializable")
}
