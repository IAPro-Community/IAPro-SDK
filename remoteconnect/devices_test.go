package remoteconnect

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func TestTrustedDeviceGrantIdentity(t *testing.T) {
	host, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostID, err := HostID(host)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := HostID(other)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := NewRegistryToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1780000000, 0)
	first, err := NewDeviceGrant(hostID, device, digest, "viewer", "Phone", now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewDeviceGrant(otherID, device, digest, "viewer", "Phone", now)
	if err != nil {
		t.Fatal(err)
	}
	if first.DeviceID == second.DeviceID || first.DeviceID == hostID || first.RevokedAt != 0 || first.RegistryRevoked {
		t.Fatal("invalid grant identity or initial state")
	}
	repeat, err := DeviceID(hostID, device)
	if err != nil || repeat != first.DeviceID {
		t.Fatal("device identity not deterministic")
	}
	for name, mutate := range map[string]func(*DeviceGrant){
		"host":       func(g *DeviceGrant) { g.HostID = otherID },
		"device":     func(g *DeviceGrant) { g.DeviceID = second.DeviceID },
		"key":        func(g *DeviceGrant) { g.PublicKey = "invalid" },
		"reader":     func(g *DeviceGrant) { g.ReaderHash = "invalid" },
		"scope":      func(g *DeviceGrant) { g.Scope = "invalid scope" },
		"label":      func(g *DeviceGrant) { g.Label = "Phone\ninvalid" },
		"time":       func(g *DeviceGrant) { g.CreatedAt = 0 },
		"revocation": func(g *DeviceGrant) { g.RegistryRevoked = true },
	} {
		t.Run(name, func(t *testing.T) {
			copy := first
			mutate(&copy)
			if !errors.Is(copy.validate(), ErrDeviceGrant) {
				t.Fatal("invalid grant accepted")
			}
		})
	}
	if _, err := NewSQLiteDeviceGrants(nil); err == nil {
		t.Fatal("missing database accepted")
	}
}
