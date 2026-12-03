package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type pairingFixtureStore struct {
	sessionFixtureStore
	enrolled int
}

func (s *pairingFixtureStore) Enroll(ctx context.Context, grant DeviceGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.enrolled != 0 || grant.validate() != nil {
		return ErrPairing
	}
	s.grant = grant
	s.enrolled++
	return nil
}

func TestPairingOfferSingleUse(t *testing.T) {
	f := newGateFixture(t)
	offer, err := f.gate.IssuePairingOffer("read")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(offer); err == nil || strings.Contains(offer.String(), offer.Secret) {
		t.Fatal("offer leaked through generic serialization")
	}
	wrong, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.gate.consumePairingOffer(offer.ID, wrong, offer.Endpoint, offer.Scope); err == nil {
		t.Fatal("wrong offer secret accepted")
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.gate.consumePairingOffer(offer.ID, offer.Secret, offer.Endpoint, offer.Scope)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("offer did not consume exactly once")
	}
}

func TestPairingRequiresOwnerApprovalOverBoundTLS(t *testing.T) {
	for _, name := range []string{"approved", "rejected", "wrong_secret", "canceled"} {
		t.Run(name, func(t *testing.T) {
			hostPub, hostKey := tlsFixtureKey(t)
			devicePub, deviceKey := tlsFixtureKey(t)
			now := time.Now()
			record, err := SignEndpoint(hostKey, "https://fixture.trycloudflare.com", 1, now, MaxTTL)
			if err != nil {
				t.Fatal(err)
			}
			store := &pairingFixtureStore{}
			gate, err := NewSessionGate(&HostIdentity{key: hostKey}, store, "https://connect.example.org", record)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			offer, err := gate.IssuePairingOffer("read")
			if err != nil {
				t.Fatal(err)
			}
			nonce, err := NewPeerNonce()
			if err != nil {
				t.Fatal(err)
			}
			binding, err := verifyPairingCandidate(record, hostPub, devicePub, offer.Audience, offer.Scope, nonce, now)
			if err != nil {
				t.Fatal(err)
			}
			_, readerHash, err := NewRegistryToken()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			type result struct {
				grant DeviceGrant
				err   error
			}
			results := make(chan result, 1)
			codes := make(chan string, 1)
			approvals := make(chan PairingApproval, 1)
			go func() {
				grant, err := gate.AcceptPairing(ctx, a, offer.ID, devicePub, binding, func(run context.Context, approval PairingApproval) (string, bool) {
					approvals <- approval
					if name == "canceled" {
						gate.CancelPairingOffer(offer.ID)
						return "Fixture", true
					}
					select {
					case code := <-codes:
						return "Fixture", name == "approved" && code == approval.ComparisonCode
					case <-run.Done():
						return "", false
					}
				})
				results <- result{grant: grant, err: err}
			}()
			conn, err := DialPeerTLS(ctx, b, deviceKey, hostPub)
			if err != nil {
				t.Fatal(err)
			}
			if err := BindPeerTLS(ctx, conn, record, hostPub, deviceKey.Public().(ed25519.PublicKey), binding, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			secret := offer.Secret
			if name == "wrong_secret" {
				secret, err = NewPeerNonce()
				if err != nil {
					t.Fatal(err)
				}
			}
			clientErr := CompletePairingClient(ctx, conn, offer.ID, secret, readerHash, func(code string) { codes <- code })
			r := <-results
			if name == "approved" {
				if clientErr != nil || r.err != nil || store.enrolled != 1 || r.grant.ReaderHash != readerHash ||
					r.grant.Scope != "read" || r.grant.PublicKey != base64.RawURLEncoding.EncodeToString(devicePub) {
					t.Fatalf("approved grant failed: %v / %v", clientErr, r.err)
				}
			} else if clientErr == nil || r.err == nil || store.enrolled != 0 {
				t.Fatal("unapproved grant persisted")
			}
			if name == "wrong_secret" && len(approvals) != 0 {
				t.Fatal("invalid secret reached local approval")
			}
			gate.mu.Lock()
			live := len(gate.sessions)
			gate.mu.Unlock()
			if live != 0 {
				t.Fatal("pairing created a product session")
			}
		})
	}
}
