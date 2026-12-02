package remoteconnect

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestPeerWireFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/peer_v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		HostPublic   string        `json:"host_public"`
		DevicePublic string        `json:"device_public"`
		DeviceSeed   string        `json:"device_seed"`
		Endpoint     Endpoint      `json:"endpoint"`
		Challenge    PeerChallenge `json:"challenge"`
		Proof        DeviceProof   `json:"proof"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	decode := func(v string) []byte {
		b, err := base64.RawURLEncoding.Strict().DecodeString(v)
		if err != nil || len(b) != 32 {
			t.Fatal("invalid fixture key")
		}
		return b
	}
	host := ed25519.PublicKey(decode(f.HostPublic))
	device := ed25519.PublicKey(decode(f.DevicePublic))
	key := ed25519.NewKeyFromSeed(decode(f.DeviceSeed))
	now := time.Unix(f.Challenge.IssuedAt, 0)
	ctx, err := NewPeerContext(f.Endpoint, host, device, "https://connect.example.org", PeerResume, f.Challenge.ClientNonce, now)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := SignDeviceProof(f.Challenge, ctx, host, key, now)
	if err != nil || proof != f.Proof {
		t.Fatal("cross-language proof mismatch")
	}
	store := PeerChallenges{pending: map[string]PeerChallenge{f.Challenge.HostNonce: f.Challenge}}
	if err := store.Consume(f.Proof, f.Endpoint, host, device, ctx.Audience, ctx.Purpose, now); err != nil {
		t.Fatal(err)
	}
}
