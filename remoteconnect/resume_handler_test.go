package remoteconnect

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func resumeRequest() *http.Request {
	r := httptest.NewRequest(http.MethodGet, RemoteStreamPath, nil)
	r.Header.Set("Origin", "https://connect.example.org")
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Connection", "keep-alive, Upgrade")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Protocol", RemoteStreamSubprotocol)
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	return r
}

func TestResumeHandlerRejectsInvalidUpgradeBeforeIO(t *testing.T) {
	f := newGateFixture(t)
	calls := 0
	handler, err := f.gate.ResumeHandler(func(w http.ResponseWriter, _ *http.Request, protocol string, max int) (BinarySocket, error) {
		calls++
		if protocol != RemoteStreamSubprotocol || max != MaxBinaryFrame {
			t.Fatal("invalid upgrade parameters")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return nil, ErrRemoteAdmission
	}, func(*RemoteSession) { t.Fatal("unadmitted channel reached serve") })
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("Origin") },
		func(r *http.Request) { r.Header.Set("Origin", "https://wrong.example.org") },
		func(r *http.Request) { r.Header.Add("Origin", "https://connect.example.org") },
		func(r *http.Request) { r.URL.RawQuery = "token=fixture" },
		func(r *http.Request) { r.URL.Path = "/other" },
		func(r *http.Request) { r.Method = http.MethodPost },
		func(r *http.Request) { r.Header.Set("Sec-WebSocket-Protocol", "other") },
		func(r *http.Request) { r.Header.Set("Sec-WebSocket-Key", "invalid") },
		func(r *http.Request) { r.Header.Set("Sec-WebSocket-Version", "12") },
	} {
		r := resumeRequest()
		mutate(r)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || calls != 0 {
			t.Fatal("invalid request reached upgrade")
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, resumeRequest())
	if calls != 1 || w.Code != http.StatusServiceUnavailable {
		t.Fatal("valid request not passed to trusted upgrade")
	}
}

func TestResumeSelectorStrictJSON(t *testing.T) {
	f := newGateFixture(t)
	raw, err := json.Marshal(f.binding)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeResumeSelector(raw)
	if err != nil || got != f.binding {
		t.Fatalf("valid selector refused: %v", err)
	}
	for _, invalid := range [][]byte{
		nil,
		bytes.Repeat([]byte("x"), MaxResumeSelectorBytes+1),
		[]byte("{}"),
		[]byte(strings.Replace(string(raw), "\"scope\":", "\"scope\":\"full\",\"scope\":", 1)),
		append(append([]byte(nil), raw[:len(raw)-1]...), []byte(",\"token\":\"fixture\"}")...),
		append(append([]byte(nil), raw...), []byte("{}")...),
		[]byte(strings.Replace(string(raw), "\"resume\"", "\"pair\"", 1)),
	} {
		if _, err := decodeResumeSelector(invalid); err == nil {
			t.Fatal("invalid selector accepted")
		}
	}
}

func TestPairingSelectorIsSeparateFromResume(t *testing.T) {
	f := newGateFixture(t)
	offer, err := f.gate.IssuePairingOffer("read")
	if err != nil {
		t.Fatal(err)
	}
	binding := f.binding
	binding.Purpose = PeerPair
	raw, err := json.Marshal(struct {
		ChannelContext
		OfferID   string `json:"offer_id"`
		PublicKey string `json:"device_public_key"`
	}{binding, offer.ID, base64.RawURLEncoding.EncodeToString(f.deviceKey.Public().(ed25519.PublicKey))})
	if err != nil {
		t.Fatal(err)
	}
	p, err := decodePairingSelector(raw)
	if err != nil || p.context != binding || p.offerID != offer.ID {
		t.Fatal("valid pairing selector refused")
	}
	if _, err := decodeResumeSelector(raw); err == nil {
		t.Fatal("pairing selector admitted as resume")
	}
	if _, err := decodePairingSelector(bytes.Replace(raw, []byte(binding.DeviceID), []byte(binding.HostID), 1)); err == nil {
		t.Fatal("mismatched candidate identity accepted")
	}
	if _, err := decodePairingSelector(append(append([]byte(nil), raw[:len(raw)-1]...), []byte(",\"secret\":\"fixture\"}")...)); err == nil {
		t.Fatal("secret-bearing selector accepted")
	}
}
