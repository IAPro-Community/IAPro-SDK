package remoteconnect

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func TestEndpointRotation(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1780000000, 0)
	first, err := SignEndpoint(key, "https://first.trycloudflare.com", 1, now, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SignEndpoint(key, "https://second.trycloudflare.com", 2, now.Add(time.Minute), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first.HostID != second.HostID || first.URL == second.URL {
		t.Fatal("URL rotation must preserve the enrolled identity")
	}
	if err := VerifyAdvance(first, pub, 0, now); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAdvance(second, pub, first.Sequence, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAdvance(first, pub, second.Sequence, now.Add(time.Minute)); !errors.Is(err, ErrSequence) {
		t.Fatalf("replay accepted or unexpected error: %v", err)
	}
}

func TestEndpointRejectsTampering(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1780000000, 0)
	record, err := SignEndpoint(key, "https://valid.trycloudflare.com", 3, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Endpoint){
		"URL":       func(e *Endpoint) { e.URL = "https://evil.trycloudflare.com" },
		"sequence":  func(e *Endpoint) { e.Sequence++ },
		"expiry":    func(e *Endpoint) { e.ExpiresAt++ },
		"host":      func(e *Endpoint) { e.HostID = "other" },
		"version":   func(e *Endpoint) { e.Version++ },
		"signature": func(e *Endpoint) { e.Signature = "" },
	} {
		t.Run(name, func(t *testing.T) {
			copy := record
			mutate(&copy)
			if err := VerifyEndpoint(copy, pub, now); err == nil {
				t.Fatal("tampered record accepted")
			}
		})
	}
	if err := VerifyEndpoint(record, other, now); !errors.Is(err, ErrIdentity) {
		t.Fatalf("wrong key: %v", err)
	}
	if err := VerifyEndpoint(record, pub, now.Add(time.Minute)); !errors.Is(err, ErrFreshness) {
		t.Fatalf("expired record: %v", err)
	}
	if err := VerifyEndpoint(record, pub, now.Add(-time.Minute)); !errors.Is(err, ErrFreshness) {
		t.Fatalf("future record: %v", err)
	}
}

func TestQuickTunnelURL(t *testing.T) {
	for _, raw := range []string{
		"http://valid.trycloudflare.com",
		"https://valid.trycloudflare.com.evil.example",
		"https://valid.trycloudflare.com@evil.example",
		"https://evil.example@valid.trycloudflare.com",
		"https://valid.trycloudflare.com:443",
		"https://valid.trycloudflare.com/",
		"https://valid.trycloudflare.com?token=x",
		"https://valid.trycloudflare.com#token",
		"https://valid.trycloudflare.com?",
		"https://127.0.0.1",
		"https://-invalid.trycloudflare.com",
		"https://invalid-.trycloudflare.com",
		"https://a.b.trycloudflare.com",
	} {
		if err := ValidateQuickTunnelURL(raw); !errors.Is(err, ErrEndpoint) {
			t.Errorf("accepted %q: %v", raw, err)
		}
	}
	if err := ValidateQuickTunnelURL("https://a-b.trycloudflare.com"); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidSigningInputs(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1780000000, 0)
	const endpoint = "https://valid.trycloudflare.com"
	if _, err := SignEndpoint(nil, endpoint, 1, now, time.Minute); !errors.Is(err, ErrIdentity) {
		t.Fatalf("invalid key: %v", err)
	}
	for _, seq := range []uint64{0, 1 << 53} {
		if _, err := SignEndpoint(key, endpoint, seq, now, time.Minute); !errors.Is(err, ErrSequence) {
			t.Fatalf("invalid sequence %d: %v", seq, err)
		}
	}
	for _, ttl := range []time.Duration{0, -time.Second, MaxTTL + time.Second} {
		if _, err := SignEndpoint(key, endpoint, 1, now, ttl); !errors.Is(err, ErrFreshness) {
			t.Fatalf("invalid TTL %v: %v", ttl, err)
		}
	}
}
