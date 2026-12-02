package remoteconnect

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

func TestRegistryGrant(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	token, digest, err := NewRegistryToken()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatal("invalid random credential")
	}
	hash := sha256.Sum256(raw)
	if digest != base64.RawURLEncoding.EncodeToString(hash[:]) || token == digest {
		t.Fatal("credential and digest mismatch")
	}
	now := time.Unix(1780000000, 0)
	allow, err := SignRegistryGrant(key, digest, GrantAllow, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyRegistryGrant(allow, pub, now); err != nil {
		t.Fatal(err)
	}
	tampered := allow
	tampered.Action = GrantRevoke
	if !errors.Is(VerifyRegistryGrant(tampered, pub, now), ErrSignature) {
		t.Fatal("tampered grant accepted")
	}
	revoke, err := SignRegistryGrant(key, digest, GrantRevoke, now)
	if err != nil || VerifyRegistryGrant(revoke, pub, now) != nil {
		t.Fatalf("invalid revocation: %v", err)
	}
	if !errors.Is(VerifyRegistryGrant(allow, pub, now.Add(GrantTTL)), ErrFreshness) {
		t.Fatal("expired operation accepted")
	}
	if _, err := SignRegistryGrant(key, digest, "controller", now); err == nil {
		t.Fatal("invalid action accepted")
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if VerifyRegistryGrant(allow, other, now) == nil {
		t.Fatal("foreign key accepted")
	}
}
