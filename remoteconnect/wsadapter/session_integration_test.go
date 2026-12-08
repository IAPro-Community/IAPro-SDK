package wsadapter

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/remoteconnect"
	"github.com/coder/websocket"
)

// These fixtures implement the host-owned ports only. The WebSocket, binary
// stream, mutual TLS, context binding, admission and effect gate are real.
type fixtureVault struct{ payload []byte }

func (v *fixtureVault) Create(_ context.Context, payload []byte) error {
	if v.payload != nil {
		return remoteconnect.ErrIdentityExists
	}
	v.payload = append([]byte(nil), payload...)
	return nil
}

func (v *fixtureVault) Load(context.Context) ([]byte, error) {
	if v.payload == nil {
		return nil, remoteconnect.ErrIdentityMissing
	}
	return append([]byte(nil), v.payload...), nil
}

type fixtureStore struct {
	mu    sync.Mutex
	grant remoteconnect.DeviceGrant
}

func (s *fixtureStore) Active(ctx context.Context, host, device string) (remoteconnect.DeviceGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.grant.HostID != host || s.grant.DeviceID != device || s.grant.RevokedAt != 0 {
		return remoteconnect.DeviceGrant{}, remoteconnect.ErrDeviceGrant
	}
	return s.grant, nil
}

func (s *fixtureStore) Revoke(ctx context.Context, host, device string, now time.Time) (remoteconnect.DeviceGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.grant.HostID != host || s.grant.DeviceID != device {
		return remoteconnect.DeviceGrant{}, remoteconnect.ErrDeviceGrant
	}
	s.grant.RevokedAt = now.Unix()
	return s.grant, nil
}

func TestAuthenticatedWebSocketResumeAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	vault := &fixtureVault{}
	identity, err := remoteconnect.ProvisionIdentity(ctx, vault)
	if err != nil {
		t.Fatal(err)
	}
	// Fixture only: extract the synthetic key to sign the test endpoint.
	hostPrivate := ed25519.NewKeyFromSeed(vault.payload[1 : 1+ed25519.SeedSize])
	hostKey := hostPrivate.Public().(ed25519.PublicKey)
	deviceKey, devicePrivate, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	endpoint, err := remoteconnect.SignEndpoint(hostPrivate, "https://fixture.trycloudflare.com", 1, now, remoteconnect.MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := remoteconnect.NewRegistryToken()
	if err != nil {
		t.Fatal(err)
	}
	grant, err := remoteconnect.NewDeviceGrant(endpoint.HostID, deviceKey, digest, "read", "Fixture", now)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := remoteconnect.NewSessionGate(identity, &fixtureStore{grant: grant}, testOrigin, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	upgrade, err := Upgrade(testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	var effects atomic.Int32
	finished := make(chan struct{})
	router, err := remoteconnect.NewOperationRouter([]remoteconnect.Operation{
		{Name: "fixture.read", Scopes: []string{"read"}, Handle: func(_ context.Context, g remoteconnect.DeviceGrant, payload json.RawMessage) (json.RawMessage, error) {
			if g.Scope != "read" || string(payload) != "null" {
				return nil, remoteconnect.ErrRemoteAdmission
			}
			effects.Add(1)
			return json.RawMessage(`{"value":"ok"}`), nil
		}},
		{Name: "fixture.write", Scopes: []string{"full"}, Handle: func(_ context.Context, _ remoteconnect.DeviceGrant, _ json.RawMessage) (json.RawMessage, error) {
			effects.Add(100)
			return json.RawMessage("null"), nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := gate.ResumeHandler(upgrade, func(s *remoteconnect.RemoteSession) {
		defer close(finished)
		router.Serve(s)
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	nonce, err := remoteconnect.NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := remoteconnect.NewPeerContext(endpoint, hostKey, deviceKey, testOrigin, remoteconnect.PeerResume, nonce, now)
	if err != nil {
		t.Fatal(err)
	}
	binding := remoteconnect.ChannelContext{PeerContext: peer, Scope: grant.Scope}
	selector, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+remoteconnect.RemoteStreamPath, &websocket.DialOptions{
		HTTPHeader:   http.Header{"Origin": []string{testOrigin}},
		Subprotocols: []string{remoteconnect.RemoteStreamSubprotocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageBinary, selector); err != nil {
		t.Fatal(err)
	}
	stream, err := remoteconnect.OpenBinaryStream(ctx, &binarySocket{conn: c, maxBytes: remoteconnect.MaxBinaryFrame})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	conn, err := remoteconnect.DialAuthorizedResume(ctx, stream, remoteconnect.ClientPeerConfig{
		Endpoint: endpoint, HostKey: hostKey, Signer: devicePrivate, Context: binding, MinSequence: endpoint.Sequence,
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := remoteconnect.NewOperationClient(conn)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := client.Call(ctx, "fixture.read", json.RawMessage("null"))
	if err != nil || reply.Status != remoteconnect.OperationOK || string(reply.Payload) != `{"value":"ok"}` || effects.Load() != 1 {
		t.Fatalf("authenticated effect not confirmed: %v", err)
	}
	for _, operation := range []string{"fixture.write", "fixture.unknown"} {
		reply, err := client.Call(ctx, operation, json.RawMessage("null"))
		if err != nil || reply.Status != remoteconnect.OperationDenied || effects.Load() != 1 {
			t.Fatal("scope or operation allowlist not enforced")
		}
	}
	if _, err := gate.Revoke(ctx, grant.DeviceID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("active handler survived revocation")
	}
	if _, err := client.Call(ctx, "fixture.read", json.RawMessage("null")); err == nil || effects.Load() != 1 {
		t.Fatal("revoked channel performed another effect")
	}
}
