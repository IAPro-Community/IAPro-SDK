package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type hostRuntimeLedger struct {
	SessionGrantStore
}

func (hostRuntimeLedger) Enroll(context.Context, DeviceGrant) error { return nil }
func (hostRuntimeLedger) PendingRegistryRevocations(context.Context, string) ([]DeviceGrant, error) {
	return nil, nil
}
func (hostRuntimeLedger) AcknowledgeRegistryRevocation(context.Context, string, string, string) error {
	return nil
}
func (hostRuntimeLedger) ActiveDiscoveryPage(context.Context, string, string, int) ([]DeviceGrant, error) {
	return nil, nil
}

type hostRuntimeRegistry struct {
	published chan Endpoint
	withdrawn chan Withdrawal
}

func (r *hostRuntimeRegistry) Publish(_ context.Context, e Endpoint, _ ed25519.PublicKey, _ string) error {
	r.published <- e
	return nil
}
func (r *hostRuntimeRegistry) Withdraw(_ context.Context, w Withdrawal, _ ed25519.PublicKey, _ string) error {
	r.withdrawn <- w
	return nil
}
func (*hostRuntimeRegistry) ChangeGrant(context.Context, RegistryGrant, ed25519.PublicKey, string) error {
	return nil
}

type hostRuntimeSequence struct{ value uint64 }

func (s *hostRuntimeSequence) NextSequence(context.Context, string) (uint64, error) {
	s.value++
	return s.value, nil
}

func TestHostRuntimeOwnsPublishedGeneration(t *testing.T) {
	fixture := newGateFixture(t)
	registry := &hostRuntimeRegistry{published: make(chan Endpoint, 2), withdrawn: make(chan Withdrawal, 2)}
	router := &OperationRouter{operations: map[string]registeredOperation{}}
	upgrade := func(http.ResponseWriter, *http.Request, string, int) (BinarySocket, error) {
		t.Error("invalid request reached upgrade")
		return nil, ErrRemoteAdmission
	}
	h, err := NewHostRuntime(fixture.gate.identity, hostRuntimeLedger{fixture.store}, registry,
		&hostRuntimeSequence{}, fixture.gate.audience, upgrade, router,
		func(context.Context, PairingApproval) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.IssuePairingOffer("read"); err == nil {
		t.Fatal("offer before publication")
	}
	for _, address := range []string{"https://first.trycloudflare.com", "https://second.trycloudflare.com"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		ready := make(chan error, 1)
		done := make(chan error, 1)
		go func() { done <- h.Run(ctx, address, func(err error) { ready <- err }) }()
		select {
		case err := <-ready:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("publication not ready")
		}
		record := <-registry.published
		offer, err := h.IssuePairingOffer("read")
		if err != nil || offer.Endpoint != record || record.URL != address {
			t.Fatal("offer differs from published record")
		}
		h.Deactivate()
		if _, err := h.IssuePairingOffer("read"); err == nil {
			t.Fatal("offer after deactivation")
		}
		response := httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, RemoteStreamPath, nil))
		if response.Code != http.StatusServiceUnavailable {
			t.Fatal("inactive stream exposed")
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("generation did not stop")
		}
		cancel()
		if withdrawn := <-registry.withdrawn; withdrawn.Sequence <= record.Sequence {
			t.Fatal("withdrawal sequence did not advance")
		}
	}
}
