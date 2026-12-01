package remoteconnect

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

const (
	GrantAllow  = "allow"
	GrantRevoke = "revoke"
	GrantTTL    = 5 * time.Minute
)

// RegistryGrant changes only discovery permission, never product session
// authorization. The reader credential must be fresh for every enrollment.
// A revoked digest cannot be reused for a new pairing.
type RegistryGrant struct {
	Version    int    `json:"version"`
	HostID     string `json:"host_id"`
	ReaderHash string `json:"reader_hash"`
	Action     string `json:"action"`
	IssuedAt   int64  `json:"issued_at"`
	ExpiresAt  int64  `json:"expires_at"`
	Signature  string `json:"signature"`
}

// NewRegistryToken creates a random discovery credential and its public
// digest. Only the digest is used for grant management.
func NewRegistryToken() (token, digest string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", errors.New("generate registry credential")
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func (g RegistryGrant) canonical() []byte {
	return []byte(fmt.Sprintf("iapro.remoteconnect.grant.v1\n%s\n%s\n%s\n%d\n%d\n",
		g.HostID, g.ReaderHash, g.Action, g.IssuedAt, g.ExpiresAt))
}

func (g RegistryGrant) validate(key ed25519.PublicKey, now time.Time) error {
	if err := validateEnvelope(g.Version, g.HostID, 1, g.IssuedAt, g.ExpiresAt, key, now); err != nil {
		return err
	}
	if g.ExpiresAt-g.IssuedAt > int64(GrantTTL/time.Second) {
		return ErrFreshness
	}
	if !validHostID(g.ReaderHash) || (g.Action != GrantAllow && g.Action != GrantRevoke) {
		return ErrRegistryCredential
	}
	return nil
}

// SignRegistryGrant must be called only after local owner authorization.
// Signing is not itself a proof that product-side device enrollment occurred.
func SignRegistryGrant(key ed25519.PrivateKey, readerHash, action string, now time.Time) (RegistryGrant, error) {
	if len(key) != ed25519.PrivateKeySize {
		return RegistryGrant{}, ErrIdentity
	}
	pub := key.Public().(ed25519.PublicKey)
	id, err := HostID(pub)
	if err != nil {
		return RegistryGrant{}, err
	}
	g := RegistryGrant{Version: Version, HostID: id, ReaderHash: readerHash, Action: action,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(GrantTTL).Unix()}
	if err := g.validate(pub, now); err != nil {
		return RegistryGrant{}, err
	}
	g.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, g.canonical()))
	return g, nil
}

func VerifyRegistryGrant(g RegistryGrant, key ed25519.PublicKey, now time.Time) error {
	if err := g.validate(key, now); err != nil {
		return err
	}
	if len(g.Signature) != base64.RawURLEncoding.EncodedLen(ed25519.SignatureSize) {
		return ErrSignature
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(g.Signature)
	if err != nil || !ed25519.Verify(key, g.canonical(), sig) {
		return ErrSignature
	}
	return nil
}
