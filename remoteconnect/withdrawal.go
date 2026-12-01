package remoteconnect

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"time"
)

// Withdrawal is a short-lived, signed request to clear discovery metadata.
// It shares the host's durable sequence with Endpoint but uses a distinct
// signing domain. A registry must retain the sequence after clearing the URL.
type Withdrawal struct {
	Version   int    `json:"version"`
	HostID    string `json:"host_id"`
	Sequence  uint64 `json:"sequence"`
	IssuedAt  int64  `json:"issued_at"`
	ExpiresAt int64  `json:"expires_at"`
	Signature string `json:"signature"`
}

func (w Withdrawal) canonical() []byte {
	return []byte(fmt.Sprintf("iapro.remoteconnect.withdrawal.v1\n%s\n%d\n%d\n%d\n",
		w.HostID, w.Sequence, w.IssuedAt, w.ExpiresAt))
}

func SignWithdrawal(key ed25519.PrivateKey, sequence uint64, now time.Time, ttl time.Duration) (Withdrawal, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Withdrawal{}, ErrIdentity
	}
	if ttl < time.Second || ttl > MaxTTL {
		return Withdrawal{}, ErrFreshness
	}
	pub := key.Public().(ed25519.PublicKey)
	id, err := HostID(pub)
	if err != nil {
		return Withdrawal{}, err
	}
	w := Withdrawal{Version: Version, HostID: id, Sequence: sequence,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()}
	if err := validateEnvelope(w.Version, w.HostID, w.Sequence, w.IssuedAt, w.ExpiresAt, pub, now); err != nil {
		return Withdrawal{}, err
	}
	w.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, w.canonical()))
	return w, nil
}

// VerifyWithdrawal authenticates the offline operation. It does not revoke
// device grants or live sessions. The registry still enforces its write ACL.
func VerifyWithdrawal(w Withdrawal, key ed25519.PublicKey, now time.Time) error {
	if err := validateEnvelope(w.Version, w.HostID, w.Sequence, w.IssuedAt, w.ExpiresAt, key, now); err != nil {
		return err
	}
	if len(w.Signature) != base64.RawURLEncoding.EncodedLen(ed25519.SignatureSize) {
		return ErrSignature
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(w.Signature)
	if err != nil || !ed25519.Verify(key, w.canonical(), sig) {
		return ErrSignature
	}
	return nil
}
