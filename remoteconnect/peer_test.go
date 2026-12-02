package remoteconnect

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerProofBindingAndReplay(t *testing.T) {
	now := time.Unix(1800000000, 0)
	hostPub, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	devicePub, deviceKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identity := &HostIdentity{key: hostKey}
	const audience = "https://connect.example.org"
	endpoint, err := SignEndpoint(hostKey, "https://fixture.trycloudflare.com", 7, now, MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	expected, err := NewPeerContext(endpoint, hostPub, devicePub, audience, PeerResume, nonce, now)
	if err != nil {
		t.Fatal(err)
	}
	var store PeerChallenges
	c, err := store.Issue(identity, endpoint, devicePub, audience, PeerResume, nonce, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyHostChallenge(c, expected, hostPub, now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*PeerChallenge){
		func(x *PeerChallenge) { x.URL = "https://other.trycloudflare.com" },
		func(x *PeerChallenge) { x.Sequence++ },
		func(x *PeerChallenge) { x.Audience = "https://other.example.org" },
		func(x *PeerChallenge) { x.Purpose = PeerPair },
		func(x *PeerChallenge) { x.DeviceID = x.HostID },
		func(x *PeerChallenge) { x.HostNonce = x.ClientNonce },
		func(x *PeerChallenge) { x.ExpiresAt++ },
		func(x *PeerChallenge) { x.Signature = "" },
	} {
		modified := c
		mutate(&modified)
		if _, err := SignDeviceProof(modified, expected, hostPub, deviceKey, now); err == nil {
			t.Fatal("tampered challenge accepted")
		}
	}
	if _, err := SignDeviceProof(c, expected, otherPub, deviceKey, now); err == nil {
		t.Fatal("unpinned host accepted")
	}
	proof, err := SignDeviceProof(c, expected, hostPub, deviceKey, now)
	if err != nil {
		t.Fatal(err)
	}
	bad := proof
	bad.Signature = c.Signature
	if err := store.Consume(bad, endpoint, hostPub, devicePub, audience, PeerResume, now); err == nil {
		t.Fatal("host signature accepted as device proof")
	}
	if err := store.Consume(proof, endpoint, hostPub, otherPub, audience, PeerResume, now); err == nil {
		t.Fatal("wrong device accepted")
	}
	if err := store.Consume(proof, endpoint, hostPub, devicePub, audience, PeerPair, now); err == nil {
		t.Fatal("cross-purpose proof accepted")
	}
	next, err := SignEndpoint(hostKey, "https://fixture.trycloudflare.com", 8, now, MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Consume(proof, next, hostPub, devicePub, audience, PeerResume, now); err == nil {
		t.Fatal("stale generation accepted")
	}
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if store.Consume(proof, endpoint, hostPub, devicePub, audience, PeerResume, now) == nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("proof consumed %d times", accepted.Load())
	}
	var restarted PeerChallenges
	if err := restarted.Consume(proof, endpoint, hostPub, devicePub, audience, PeerResume, now); err == nil {
		t.Fatal("proof survived runtime restart")
	}
}

func TestPeerChallengeCapacityAndExpiry(t *testing.T) {
	now := time.Unix(1800000000, 0)
	hostPub, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	devicePub, deviceKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identity := &HostIdentity{key: hostKey}
	const audience = "https://connect.example.org"
	endpoint, err := SignEndpoint(hostKey, "https://fixture.trycloudflare.com", 1, now, MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	var store PeerChallenges
	var first PeerChallenge
	for i := 0; i < MaxPendingPeerChallenges; i++ {
		c, err := store.Issue(identity, endpoint, devicePub, audience, PeerPair, nonce, now)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = c
		}
	}
	if _, err := store.Issue(identity, endpoint, devicePub, audience, PeerPair, nonce, now); !errors.Is(err, ErrPeerCapacity) {
		t.Fatal("unbounded pending store")
	}
	expected, err := NewPeerContext(endpoint, hostPub, devicePub, audience, PeerPair, nonce, now)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := SignDeviceProof(first, expected, hostPub, deviceKey, now)
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(PeerTTL)
	if err := store.Consume(proof, endpoint, hostPub, devicePub, audience, PeerPair, later); err == nil {
		t.Fatal("expired proof accepted")
	}
	if _, err := store.Issue(identity, endpoint, devicePub, audience, PeerPair, nonce, later); err != nil {
		t.Fatal("expired challenges were not reclaimed")
	}
}
