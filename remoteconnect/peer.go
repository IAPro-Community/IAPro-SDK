package remoteconnect

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

const (
	PeerTTL                  = 60 * time.Second
	PeerPair                 = "pair"
	PeerResume               = "resume"
	MaxPendingPeerChallenges = 256
)

var (
	ErrPeerProof    = errors.New("invalid or expired peer proof")
	ErrPeerCapacity = errors.New("peer challenge capacity exhausted")
	peerAudience    = regexp.MustCompile(`^https://[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// PeerContext binds a handshake to a verified discovery record, the configured
// product origin, a particular device, an explicit purpose and a fresh client
// nonce. It is public metadata, not a session or an authorization.
type PeerContext struct {
	Audience    string `json:"audience"`
	HostID      string `json:"host_id"`
	DeviceID    string `json:"device_id"`
	URL         string `json:"url"`
	Sequence    uint64 `json:"sequence"`
	Purpose     string `json:"purpose"`
	ClientNonce string `json:"client_nonce"`
}

// PeerChallenge is signed by the pinned host key. DeviceProof signs this exact
// transcript with a distinct domain. Neither value is a bearer credential.
type PeerChallenge struct {
	Version int `json:"version"`
	PeerContext
	HostNonce string `json:"host_nonce"`
	IssuedAt  int64  `json:"issued_at"`
	ExpiresAt int64  `json:"expires_at"`
	Signature string `json:"signature"`
}

type DeviceProof struct {
	HostNonce string `json:"host_nonce"`
	Signature string `json:"signature"`
}

// NewPeerNonce generates a fresh 256-bit public challenge nonce.
func NewPeerNonce() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", ErrPeerProof
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// NewPeerContext must receive a verified endpoint and an independently pinned
// host key, never a key taken from the untrusted peer. Audience is a trusted
// configured product origin. A client creates a new nonce for every attempt.
func NewPeerContext(endpoint Endpoint, hostKey, deviceKey ed25519.PublicKey, audience, purpose, clientNonce string, now time.Time) (PeerContext, error) {
	if err := VerifyEndpoint(endpoint, hostKey, now); err != nil {
		return PeerContext{}, err
	}
	id, err := DeviceID(endpoint.HostID, deviceKey)
	if err != nil || hostKey.Equal(deviceKey) || len(audience) > 261 || !peerAudience.MatchString(audience) ||
		!validRegistryToken(clientNonce) || (purpose != PeerPair && purpose != PeerResume) {
		return PeerContext{}, ErrPeerProof
	}
	return PeerContext{
		Audience: audience, HostID: endpoint.HostID, DeviceID: id,
		URL: endpoint.URL, Sequence: endpoint.Sequence, Purpose: purpose, ClientNonce: clientNonce,
	}, nil
}

func (c PeerChallenge) canonical(domain string) []byte {
	return []byte(fmt.Sprintf("iapro.remoteconnect.%s.v1\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%d\n%d\n",
		domain, c.Audience, c.HostID, c.DeviceID, c.URL, c.Sequence, c.Purpose,
		c.ClientNonce, c.HostNonce, c.IssuedAt, c.ExpiresAt))
}

func (c PeerChallenge) deviceMessage() []byte {
	return append(c.canonical("device-proof"), []byte(c.Signature+"\n")...)
}

func verifyPeerSignature(key ed25519.PublicKey, message []byte, signature string) bool {
	if len(key) != ed25519.PublicKeySize || len(signature) != base64.RawURLEncoding.EncodedLen(ed25519.SignatureSize) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	return err == nil && ed25519.Verify(key, message, raw)
}

// VerifyHostChallenge requires the client's independently constructed context.
// In particular, never construct expected from the received challenge itself.
// This proves key possession over the transcript, not protection against an
// active relay. No reusable secret should be sent based only on this proof.
func VerifyHostChallenge(c PeerChallenge, expected PeerContext, hostKey ed25519.PublicKey, now time.Time) error {
	id, err := HostID(hostKey)
	n := now.Unix()
	if err != nil || c.Version != Version || c.HostID != id || c.PeerContext != expected ||
		!validHostID(c.DeviceID) || len(c.Audience) > 261 || !peerAudience.MatchString(c.Audience) ||
		ValidateQuickTunnelURL(c.URL) != nil || c.Sequence == 0 || c.Sequence > (1<<53)-1 ||
		(c.Purpose != PeerPair && c.Purpose != PeerResume) ||
		!validRegistryToken(c.ClientNonce) || !validRegistryToken(c.HostNonce) ||
		c.IssuedAt <= 0 || c.IssuedAt > n+int64(MaxClockSkew/time.Second) ||
		c.IssuedAt < n-int64(PeerTTL/time.Second) || c.ExpiresAt <= n ||
		c.ExpiresAt <= c.IssuedAt || c.ExpiresAt-c.IssuedAt > int64(PeerTTL/time.Second) {
		return ErrPeerProof
	}
	if !verifyPeerSignature(hostKey, c.canonical("host-challenge"), c.Signature) {
		return ErrPeerProof
	}
	return nil
}

// SignDeviceProof verifies the host before using the device key. Browser
// implementations may use the same canonical transcript with Web Crypto.
func SignDeviceProof(c PeerChallenge, expected PeerContext, hostKey ed25519.PublicKey, deviceKey ed25519.PrivateKey, now time.Time) (DeviceProof, error) {
	if len(deviceKey) != ed25519.PrivateKeySize || VerifyHostChallenge(c, expected, hostKey, now) != nil {
		return DeviceProof{}, ErrPeerProof
	}
	pub := deviceKey.Public().(ed25519.PublicKey)
	id, err := DeviceID(c.HostID, pub)
	if err != nil || id != c.DeviceID || hostKey.Equal(pub) {
		return DeviceProof{}, ErrPeerProof
	}
	return DeviceProof{HostNonce: c.HostNonce, Signature: base64.RawURLEncoding.EncodeToString(ed25519.Sign(deviceKey, c.deviceMessage()))}, nil
}

// PeerChallenges is a bounded, process-local, single-use challenge store.
// A host must use one store per active runtime and enforce request limits
// before Issue. Restart discards all pending challenges; do not persist or
// restore them. This does not coordinate multiple host processes.
type PeerChallenges struct {
	mu      sync.Mutex
	pending map[string]PeerChallenge
}

// Issue uses the host's CURRENT signed endpoint, not a client-supplied URL or
// sequence. The host must check its actual tunnel ownership/generation and
// owner-approved pairing intent or existing grant before invoking this method.
func (s *PeerChallenges) Issue(identity *HostIdentity, active Endpoint, deviceKey ed25519.PublicKey, audience, purpose, clientNonce string, now time.Time) (PeerChallenge, error) {
	if s == nil || identity == nil || len(identity.key) != ed25519.PrivateKeySize {
		return PeerChallenge{}, ErrPeerProof
	}
	pub := identity.key.Public().(ed25519.PublicKey)
	ctx, err := NewPeerContext(active, pub, deviceKey, audience, purpose, clientNonce, now)
	if err != nil {
		return PeerChallenge{}, err
	}
	nonce, err := NewPeerNonce()
	if err != nil {
		return PeerChallenge{}, err
	}
	expires := now.Add(PeerTTL).Unix()
	if active.ExpiresAt < expires {
		expires = active.ExpiresAt
	}
	c := PeerChallenge{Version: Version, PeerContext: ctx, HostNonce: nonce, IssuedAt: now.Unix(), ExpiresAt: expires}
	c.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(identity.key, c.canonical("host-challenge")))
	if err := VerifyHostChallenge(c, ctx, pub, now); err != nil {
		return PeerChallenge{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, item := range s.pending {
		if item.ExpiresAt <= now.Unix() {
			delete(s.pending, k)
		}
	}
	if len(s.pending) >= MaxPendingPeerChallenges {
		return PeerChallenge{}, ErrPeerCapacity
	}
	if _, exists := s.pending[nonce]; exists {
		return PeerChallenge{}, ErrPeerProof
	}
	if s.pending == nil {
		s.pending = make(map[string]PeerChallenge)
	}
	s.pending[nonce] = c
	return c, nil
}

// Consume verifies the proof against the stored transcript, the CURRENT
// host-owned endpoint and independently known device key, then removes the
// challenge atomically. Failed proofs do not consume a challenge. The host
// must independently recheck owner approval, grant/revocation, role and tunnel
// generation atomically at session admission. Consume never creates a session.
// The caller must not turn proof alone into a transferable bearer session.
func (s *PeerChallenges) Consume(proof DeviceProof, active Endpoint, hostKey, deviceKey ed25519.PublicKey, audience, purpose string, now time.Time) error {
	if s == nil || !validRegistryToken(proof.HostNonce) {
		return ErrPeerProof
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.pending[proof.HostNonce]
	if !ok {
		return ErrPeerProof
	}
	if c.ExpiresAt <= now.Unix() {
		delete(s.pending, proof.HostNonce)
		return ErrPeerProof
	}
	expected, err := NewPeerContext(active, hostKey, deviceKey, audience, purpose, c.ClientNonce, now)
	if err != nil || VerifyHostChallenge(c, expected, hostKey, now) != nil ||
		!verifyPeerSignature(deviceKey, c.deviceMessage(), proof.Signature) {
		return ErrPeerProof
	}
	delete(s.pending, proof.HostNonce)
	return nil
}
