//go:build remoteconnect_native_host

// Test-only native host for real browser interoperability. Do not distribute.
// All keys are synthetic; local approval is controlled by a private test pipe.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	rc "github.com/IAPro-Community/IAPro-SDK/remoteconnect"
	"github.com/IAPro-Community/IAPro-SDK/remoteconnect/wsadapter"
)

const origin = "https://remoteconnect.test"

type vault struct{ payload []byte }

func (v *vault) Create(_ context.Context, payload []byte) error {
	if v.payload != nil {
		return rc.ErrIdentityExists
	}
	v.payload = append([]byte(nil), payload...)
	return nil
}

func (v *vault) Load(context.Context) ([]byte, error) {
	if v.payload == nil {
		return nil, rc.ErrIdentityMissing
	}
	return append([]byte(nil), v.payload...), nil
}

var output sync.Mutex

func emit(value any) {
	output.Lock()
	defer output.Unlock()
	_ = json.NewEncoder(os.Stdout).Encode(value)
}

type ledger struct {
	mu    sync.Mutex
	grant rc.DeviceGrant
}

func (s *ledger) Enroll(ctx context.Context, g rc.DeviceGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || (s.grant.DeviceID != "" && s.grant.RevokedAt == 0) {
		return rc.ErrDeviceGrant
	}
	s.grant = g
	emit(map[string]any{"type": "enrolled", "reader_hash": g.ReaderHash})
	return nil
}

func (s *ledger) Active(ctx context.Context, host, device string) (rc.DeviceGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.grant.HostID != host || s.grant.DeviceID != device || s.grant.RevokedAt != 0 {
		return rc.DeviceGrant{}, rc.ErrDeviceGrant
	}
	return s.grant, nil
}

func (s *ledger) Revoke(ctx context.Context, host, device string, now time.Time) (rc.DeviceGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.grant.HostID != host || s.grant.DeviceID != device {
		return rc.DeviceGrant{}, rc.ErrDeviceGrant
	}
	s.grant.RevokedAt = now.Unix()
	return s.grant, nil
}

func (s *ledger) device() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant.DeviceID
}

func run() error {
	if len(os.Args) != 3 {
		return errors.New("fixture requires temporary certificate and key")
	}
	ctx := context.Background()
	v := &vault{}
	identity, err := rc.ProvisionIdentity(ctx, v)
	if err != nil {
		return err
	}
	defer clear(v.payload)
	hostKey := ed25519.NewKeyFromSeed(v.payload[1 : 1+ed25519.SeedSize])
	defer clear(hostKey)
	store := &ledger{}
	approval := make(chan string, 1)
	approve := func(ctx context.Context, p rc.PairingApproval) (string, bool) {
		emit(map[string]any{"type": "approval", "code": p.ComparisonCode})
		select {
		case code := <-approval:
			return "Chromium fixture", code == p.ComparisonCode
		case <-ctx.Done():
			return "", false
		}
	}
	var publicURL string
	router, err := rc.NewOperationRouter([]rc.Operation{
		{Name: "session.open", Scopes: []string{"read"}, Handle: func(_ context.Context, _ rc.DeviceGrant, payload json.RawMessage) (json.RawMessage, error) {
			var request struct {
				Route string `json:"route"`
			}
			if err := json.Unmarshal(payload, &request); err != nil {
				return nil, rc.ErrOperationProtocol
			}
			// One screen stands for a host that allows the launcher to frame it.
			address := publicURL + "/#session=fixture" + request.Route
			if request.Route == "/framed" {
				address = publicURL + "/#session=fixture&embed=1"
			}
			return json.Marshal(map[string]string{"url": address, "machine": "Fixture computer"})
		}},
		{Name: "fixture.read", Scopes: []string{"read"}, Handle: func(_ context.Context, _ rc.DeviceGrant, payload json.RawMessage) (json.RawMessage, error) {
			if string(payload) != "null" {
				return nil, rc.ErrOperationProtocol
			}
			return json.RawMessage(`{"value":"native-host"}`), nil
		}},
		{Name: "fixture.write", Scopes: []string{"full"}, Handle: func(_ context.Context, _ rc.DeviceGrant, _ json.RawMessage) (json.RawMessage, error) {
			emit(map[string]any{"type": "unexpected-write"})
			return json.RawMessage("null"), nil
		}},
	})
	if err != nil {
		return err
	}
	upgrade, err := wsadapter.Upgrade(origin)
	if err != nil {
		return err
	}
	var mu sync.RWMutex
	var gate *rc.SessionGate
	var handler http.Handler
	var endpoint rc.Endpoint
	replace := func(address string, sequence uint64) error {
		next, err := rc.SignEndpoint(hostKey, address, sequence, time.Now(), rc.MaxTTL)
		if err != nil {
			return err
		}
		newGate, err := rc.NewSessionGate(identity, store, origin, next)
		if err != nil {
			return err
		}
		newHandler, err := newGate.PairingAndResumeHandler(upgrade, router.Serve, approve)
		if err != nil {
			newGate.Close()
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		if gate != nil {
			gate.Close()
		}
		gate, handler, endpoint, publicURL = newGate, newHandler, next, next.URL
		return nil
	}
	if err := replace("https://fixture.trycloudflare.com", 1); err != nil {
		return err
	}
	defer func() { gate.Close() }()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>host interface</title><script>if(parent!==window)parent.postMessage({type:"remoteconnect:ready"},"*")</script>`))
	})
	mux.HandleFunc(rc.RemoteStreamPath, func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		h := handler
		mu.RUnlock()
		h.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192}
	defer server.Close()
	go func() {
		if err := server.ServeTLS(listener, os.Args[1], os.Args[2]); err != nil && !errors.Is(err, http.ErrServerClosed) {
			emit(map[string]any{"type": "failure"})
		}
	}()
	offer, err := gate.IssuePairingOffer("read")
	if err != nil {
		return err
	}
	link, err := offer.LauncherURL(time.Now())
	if err != nil {
		return err
	}
	emit(map[string]any{"type": "ready", "port": listener.Addr().(*net.TCPAddr).Port,
		"fragment": strings.TrimPrefix(link, origin+"/"), "endpoint": endpoint, "host_key": offer.HostPublicKey})
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64), 256)
	for scanner.Scan() {
		command := scanner.Text()
		switch {
		case strings.HasPrefix(command, "approve ") && len(command) == 14:
			select {
			case approval <- strings.TrimPrefix(command, "approve "):
			default:
				return errors.New("duplicate fixture approval")
			}
		case command == "rotate":
			if err := replace("https://rotated.trycloudflare.com", 2); err != nil {
				return err
			}
			emit(map[string]any{"type": "rotated", "endpoint": endpoint})
		case command == "revoke":
			if _, err := gate.Revoke(ctx, store.device()); err != nil {
				return err
			}
			emit(map[string]any{"type": "revoked"})
		case command == "offer":
			offer, err := gate.IssuePairingOffer("read")
			if err != nil {
				return err
			}
			link, err := offer.LauncherURL(time.Now())
			if err != nil {
				return err
			}
			emit(map[string]any{"type": "offer", "link": link})
		case command == "stop":
			return nil
		default:
			return errors.New("invalid fixture command")
		}
	}
	return scanner.Err()
}

func main() {
	if run() != nil {
		emit(map[string]any{"type": "failure"})
		os.Exit(1)
	}
}
