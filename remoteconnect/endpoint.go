// Package remoteconnect defines transport-neutral discovery primitives.
// Endpoint authentication does not grant permission to use the host API.
package remoteconnect

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	Version      = 1
	MaxTTL       = 20 * time.Minute
	MaxClockSkew = 30 * time.Second
)

var (
	ErrIdentity  = errors.New("invalid or untrusted host identity")
	ErrEndpoint  = errors.New("invalid quick tunnel endpoint")
	ErrFreshness = errors.New("invalid or expired endpoint lifetime")
	ErrSignature = errors.New("invalid endpoint signature")
	ErrSequence  = errors.New("endpoint sequence must advance")
	quickHost    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.trycloudflare\.com$`)
)

// Endpoint is public discovery metadata. Never include session credentials.
// Sequence must be persisted and allocated atomically by the host per identity.
type Endpoint struct {
	Version   int    `json:"version"`
	HostID    string `json:"host_id"`
	URL       string `json:"url"`
	Sequence  uint64 `json:"sequence"`
	IssuedAt  int64  `json:"issued_at"`
	ExpiresAt int64  `json:"expires_at"`
	Signature string `json:"signature"`
}

// HostID identifies the enrolled public key, not an IP, URL or machine name.
func HostID(key ed25519.PublicKey) (string, error) {
	if len(key) != ed25519.PublicKeySize {
		return "", ErrIdentity
	}
	hash := sha256.Sum256(key)
	return base64.RawURLEncoding.EncodeToString(hash[:]), nil
}

// ValidateQuickTunnelURL accepts canonical HTTPS origins only. This does not
// establish ownership of an endpoint or authorize connections to it.
func ValidateQuickTunnelURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		u.Opaque != "" || u.RawPath != "" || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		!quickHost.MatchString(u.Host) || raw != "https://"+u.Host {
		return ErrEndpoint
	}
	return nil
}

// ValidateEndpointURL accepts either a canonical Quick Tunnel HTTPS origin or
// an exact host-configured HTTPS origin from allowedOrigins (for example, a
// product's named tunnel or direct VPS endpoint). Non-HTTPS schemes, paths,
// query strings, fragments, userinfo, and unlisted hosts are rejected.
func ValidateEndpointURL(raw string, allowedOrigins ...string) error {
	if ValidateQuickTunnelURL(raw) == nil {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		u.Opaque != "" || u.RawPath != "" || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Host == "" || raw != "https://"+u.Host {
		return ErrEndpoint
	}
	canonical := "https://" + strings.ToLower(u.Host)
	for _, allowed := range allowedOrigins {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		au, aerr := url.Parse(allowed)
		if aerr != nil || au.Scheme != "https" || au.User != nil ||
			au.Path != "" || au.RawQuery != "" || au.Fragment != "" ||
			au.Host == "" || allowed != "https://"+au.Host {
			continue
		}
		if canonical == "https://"+strings.ToLower(au.Host) {
			return nil
		}
	}
	return ErrEndpoint
}

// canonical returns the versioned ASCII signing input. Fields cannot contain
// line breaks after validation. Integers are decimal; timestamps are Unix seconds.
func (e Endpoint) canonical() []byte {
	return []byte(fmt.Sprintf("iapro.remoteconnect.endpoint.v1\n%s\n%s\n%d\n%d\n%d\n",
		e.HostID, e.URL, e.Sequence, e.IssuedAt, e.ExpiresAt))
}

func (e Endpoint) validate(key ed25519.PublicKey, now time.Time) error {
	if err := validateEnvelope(e.Version, e.HostID, e.Sequence, e.IssuedAt, e.ExpiresAt, key, now); err != nil {
		return err
	}
	return ValidateQuickTunnelURL(e.URL)
}

func validateEnvelope(version int, hostID string, sequence uint64, issuedAt, expiresAt int64, key ed25519.PublicKey, now time.Time) error {
	id, err := HostID(key)
	if err != nil || hostID != id || version != Version {
		return ErrIdentity
	}
	// Use safe bounded comparisons before subtracting attacker-controlled integers.
	n := now.Unix()
	if issuedAt <= 0 || issuedAt > n+int64(MaxClockSkew/time.Second) ||
		issuedAt < n-int64(MaxTTL/time.Second) || expiresAt <= n ||
		expiresAt <= issuedAt || expiresAt-issuedAt > int64(MaxTTL/time.Second) {
		return ErrFreshness
	}
	// JSON consumers must be able to represent sequences exactly.
	if sequence == 0 || sequence > (1<<53)-1 {
		return ErrSequence
	}
	return nil
}

// SignEndpoint builds a short-lived signed endpoint using a host-owned key.
// Key storage, enrollment, sequence persistence, and user consent are host duties.
func SignEndpoint(key ed25519.PrivateKey, rawURL string, sequence uint64, now time.Time, ttl time.Duration) (Endpoint, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Endpoint{}, ErrIdentity
	}
	pub := key.Public().(ed25519.PublicKey)
	id, err := HostID(pub)
	if err != nil {
		return Endpoint{}, err
	}
	if ttl < time.Second || ttl > MaxTTL {
		return Endpoint{}, ErrFreshness
	}
	e := Endpoint{Version: Version, HostID: id, URL: rawURL, Sequence: sequence,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()}
	if err := e.validate(pub, now); err != nil {
		return Endpoint{}, err
	}
	e.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, e.canonical()))
	return e, nil
}

// VerifyEndpoint requires a public key pinned during trusted enrollment.
// It verifies discovery metadata, NOT the peer at that endpoint. The client
// must independently prove live host key possession before sending secrets.
func VerifyEndpoint(e Endpoint, pinnedKey ed25519.PublicKey, now time.Time) error {
	if err := e.validate(pinnedKey, now); err != nil {
		return err
	}
	if len(e.Signature) != base64.RawURLEncoding.EncodedLen(ed25519.SignatureSize) {
		return ErrSignature
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(e.Signature)
	if err != nil || !ed25519.Verify(pinnedKey, e.canonical(), sig) {
		return ErrSignature
	}
	return nil
}

// VerifyAdvance is the registry write gate. Persist the new sequence with
// compare-and-swap in the same transaction as the record. An expired/deleted
// endpoint must not reset the stored high-water mark for an enrolled host.
func VerifyAdvance(e Endpoint, pinnedKey ed25519.PublicKey, previous uint64, now time.Time) error {
	if err := VerifyEndpoint(e, pinnedKey, now); err != nil {
		return err
	}
	if e.Sequence <= previous {
		return ErrSequence
	}
	return nil
}
