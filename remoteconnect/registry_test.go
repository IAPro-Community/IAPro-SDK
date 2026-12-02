package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegistryClient(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	id, err := HostID(pub)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var current Endpoint
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/v1/endpoint":
			var record Endpoint
			if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if err := VerifyAdvance(record, pub, current.Sequence, time.Now()); err != nil {
				w.WriteHeader(http.StatusConflict)
				return
			}
			current = record
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/endpoint/"+id:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(current)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := NewRegistryClient(server.URL, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i, address := range []string{"https://first.trycloudflare.com", "https://second.trycloudflare.com"} {
		sequence := uint64(i + 1)
		record, err := SignEndpoint(priv, address, sequence, time.Now(), 15*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Publish(ctx, record, pub, token); err != nil {
			t.Fatal(err)
		}
		got, err := client.Resolve(ctx, pub, token, sequence)
		if err != nil || got != record {
			t.Fatalf("resolve failed: %v", err)
		}
	}
	if _, err := client.Resolve(ctx, pub, token, 3); !errors.Is(err, ErrSequence) {
		t.Fatalf("rollback accepted: %v", err)
	}
	if _, err := client.Resolve(ctx, pub, "invalid", 0); !errors.Is(err, ErrRegistryCredential) {
		t.Fatalf("invalid credential accepted: %v", err)
	}
}

func TestRegistryRejectsRedirect(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client, err := NewRegistryClient(server.URL, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if _, err := client.Resolve(context.Background(), pub, token, 0); err == nil {
		t.Fatal("redirect accepted")
	}
	if followed.Load() {
		t.Fatal("registry client followed redirect")
	}
	for _, origin := range []string{"http://registry.example", "https://registry.example/path", "https://user@registry.example", "https://registry.example?secret=x"} {
		if _, err := NewRegistryClient(origin, nil); err == nil {
			t.Errorf("accepted invalid origin %q", origin)
		}
	}
}
