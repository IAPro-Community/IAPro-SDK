package remoteconnect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestHostEnrollmentCheck(t *testing.T) {
	ctx := context.Background()
	h, err := ProvisionIdentity(ctx, &memoryVault{})
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := h.Enrollment()
	if err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Bool
	allowed.Store(true)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed.Load() || r.Method != http.MethodGet ||
			r.URL.Path != "/v1/enrollment/"+enrollment.HostID ||
			r.Header.Get("Authorization") != "Bearer "+h.publisherToken() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewRegistryClient(server.URL, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.CheckEnrollment(ctx, client); err != nil {
		t.Fatal(err)
	}
	allowed.Store(false)
	if err := h.CheckEnrollment(ctx, client); err == nil {
		t.Fatal("disabled enrollment accepted")
	}
	if err := h.CheckEnrollment(ctx, nil); err == nil {
		t.Fatal("missing registry accepted")
	}
}
