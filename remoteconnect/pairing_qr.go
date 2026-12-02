package remoteconnect

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"time"
)

const MaxPairingURLBytes = 1400

// LauncherURL deliberately exports a local-owner-issued offer into a QR
// fragment. Never log the returned URL or send it to analytics, a QR service
// or an HTTP request. The launcher must remove the fragment before other
// processing. The pin is trusted ONLY from the local owner's QR display.
func (o PairingOffer) LauncherURL(now time.Time) (string, error) {
	if !validRegistryToken(o.ID) || !validRegistryToken(o.Secret) || o.ID == o.Secret ||
		!validRegistryToken(o.HostPublicKey) || !deviceScope.MatchString(o.Scope) ||
		len(o.Audience) > 261 || !peerAudience.MatchString(o.Audience) ||
		o.ExpiresAt <= now.Unix() || o.ExpiresAt > now.Add(PairingOfferTTL).Unix() ||
		o.ExpiresAt > o.Endpoint.ExpiresAt {
		return "", ErrPairing
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(o.HostPublicKey)
	if err != nil || VerifyEndpoint(o.Endpoint, ed25519.PublicKey(key), now) != nil {
		return "", ErrPairing
	}
	// Compact, positional v1 wire format keeps the QR reasonably scannable.
	payload, err := json.Marshal([]any{Version, o.ID, o.Secret, o.HostPublicKey, o.Scope, o.ExpiresAt,
		o.Endpoint.URL, o.Endpoint.Sequence, o.Endpoint.IssuedAt, o.Endpoint.ExpiresAt, o.Endpoint.Signature})
	if err != nil {
		return "", ErrPairing
	}
	link := o.Audience + "/#rc1=" + base64.RawURLEncoding.EncodeToString(payload)
	if len(link) > MaxPairingURLBytes {
		return "", ErrPairing
	}
	return link, nil
}
