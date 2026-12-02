package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

const (
	PairingOfferTTL  = 5 * time.Minute
	MaxPairingOffers = 8
)

var ErrPairing = errors.New("remote pairing unavailable or not approved")

// PairingOffer is issued only by an explicitly authenticated local owner.
// Secret belongs in a trusted QR fragment, never in a query, log, selector
// or registry. Its possession does not authorize product access.
type PairingOffer struct {
	ID            string
	Secret        string
	Audience      string
	Endpoint      Endpoint
	HostPublicKey string
	Scope         string
	ExpiresAt     int64
}

func (PairingOffer) String() string               { return "remoteconnect.PairingOffer[redacted]" }
func (o PairingOffer) GoString() string           { return o.String() }
func (PairingOffer) MarshalJSON() ([]byte, error) { return nil, ErrPairing }

type pairingOfferState struct {
	digest   [32]byte
	endpoint Endpoint
	scope    string
	expires  int64
}

func pairingDigest(secret string) ([32]byte, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(secret)
	if err != nil || len(raw) != 32 || !validRegistryToken(secret) {
		return [32]byte{}, ErrPairing
	}
	defer clear(raw)
	return sha256.Sum256(raw), nil
}

// IssuePairingOffer is a LOCAL owner operation. The scope is fixed by the
// trusted product policy before issuance, not selected by the remote peer.
// Refreshing presence invalidates offers based on the old signed record.
func (g *SessionGate) IssuePairingOffer(scope string) (PairingOffer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.closed || !deviceScope.MatchString(scope) || VerifyEndpoint(g.endpoint, g.hostKey, now) != nil {
		return PairingOffer{}, ErrPairing
	}
	for id, offer := range g.offers {
		if offer.expires <= now.Unix() || offer.endpoint != g.endpoint {
			delete(g.offers, id)
		}
	}
	if len(g.offers) >= MaxPairingOffers {
		return PairingOffer{}, ErrPairing
	}
	id, err := NewPeerNonce()
	if err != nil {
		return PairingOffer{}, ErrPairing
	}
	secret, err := NewPeerNonce()
	if err != nil {
		return PairingOffer{}, ErrPairing
	}
	digest, err := pairingDigest(secret)
	if err != nil {
		return PairingOffer{}, ErrPairing
	}
	if _, exists := g.offers[id]; exists {
		return PairingOffer{}, ErrPairing
	}
	expires := min(now.Add(PairingOfferTTL).Unix(), g.endpoint.ExpiresAt)
	g.offers[id] = pairingOfferState{digest: digest, endpoint: g.endpoint, scope: scope, expires: expires}
	return PairingOffer{ID: id, Secret: secret, Audience: g.audience, Endpoint: g.endpoint,
		HostPublicKey: base64.RawURLEncoding.EncodeToString(g.hostKey), Scope: scope, ExpiresAt: expires}, nil
}

// CancelPairingOffer is a local owner operation. Also cancels pending approval for that offer; cannot undo a completed grant.
func (g *SessionGate) CancelPairingOffer(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.offers, id)
	for p := range g.pending {
		if p.offerID == id {
			p.cancel()
			_ = p.stream.Close()
		}
	}
}

// consumePairingOffer is called only after mutual TLS and context binding.
// It consumes a valid offer atomically; a failed secret does not consume it.
// No credential or authorization is created by consumption.
func (g *SessionGate) consumePairingOffer(id, secret string, record Endpoint, scope string) (int64, error) {
	digest, err := pairingDigest(secret)
	if err != nil {
		return 0, ErrPairing
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	offer, ok := g.offers[id]
	if g.closed || !ok || offer.expires <= time.Now().Unix() || offer.endpoint != record ||
		g.endpoint != record || offer.scope != scope || subtle.ConstantTimeCompare(digest[:], offer.digest[:]) != 1 {
		return 0, ErrPairing
	}
	delete(g.offers, id)
	return offer.expires, nil
}

// PairingApproval is shown to a trusted LOCAL owner. Code is derived from
// this TLS connection's exporter and must be compared on both devices.
// The code is not a password and must not be accepted as a remote credential.
type PairingApproval struct {
	OfferID         string
	DeviceID        string
	DevicePublicKey string
	Scope           string
	Label           string
	ComparisonCode  string
	ExpiresAt       int64
}

// PairingGrantStore extends the durable grant ledger. Implementations must
// be create-only; all grant writes are serialized through the gate.
type PairingGrantStore interface {
	SessionGrantStore
	Enroll(context.Context, DeviceGrant) error
}

// pairingApprovalCode displays six decimal digits of a TLS exporter.
// The 6-digit comparison is supplementary to the high-entropy offer and
// independently pinned host key, not a substitute for either.
func pairingApprovalCode(material []byte) (string, error) {
	if len(material) != 32 {
		return "", ErrPairing
	}
	n := uint32(material[0])<<24 | uint32(material[1])<<16 | uint32(material[2])<<8 | uint32(material[3])
	return fmt.Sprintf("%06d", n%1000000), nil
}

// verifyPairingCandidate validates the immutable public candidate identity.
func verifyPairingCandidate(record Endpoint, hostKey, deviceKey ed25519.PublicKey, audience, scope, nonce string, now time.Time) (ChannelContext, error) {
	peer, err := NewPeerContext(record, hostKey, deviceKey, audience, PeerPair, nonce, now)
	if err != nil || !deviceScope.MatchString(scope) {
		return ChannelContext{}, ErrPairing
	}
	return ChannelContext{PeerContext: peer, Scope: scope}, nil
}
