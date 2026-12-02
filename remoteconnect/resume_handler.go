package remoteconnect

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	RemoteStreamPath        = "/remote-connect/v1/stream"
	RemoteStreamSubprotocol = "iapro-remoteconnect-v1"
	MaxResumeSelectorBytes  = 2048
	maxPendingUpgrades      = 16
)

// BinaryUpgrade is supplied by a reviewed RFC 6455 implementation. It must
// enforce the requested subprotocol, disable compression, bound message
// allocation, validate frame masking and control messages, and return a
// BinarySocket that honors cancellation. It owns HTTP error handling and
// must not write a second response after upgrading.
type BinaryUpgrade func(http.ResponseWriter, *http.Request, string, int) (BinarySocket, error)

// ResumeHandler composes the HTTP boundary, bounded selector and authenticated
// session gate. It accepts only existing grants; there is no anonymous pairing,
// general HTTP proxy, automatic tunnel or cookie-based authorization.
// Serve must block until the channel is done and use WithAuthorized for every
// privileged effect. The host must additionally rate-limit requests before
// this handler and close the gate on tunnel-generation changes.
func (g *SessionGate) ResumeHandler(upgrade BinaryUpgrade, serve func(*RemoteSession)) (http.Handler, error) {
	if g == nil || upgrade == nil || serve == nil {
		return nil, ErrRemoteAdmission
	}
	slots := make(chan struct{}, maxPendingUpgrades)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !validResumeUpgrade(r, g.audience) {
			http.Error(w, "remote connection unavailable", http.StatusForbidden)
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			http.Error(w, "remote connection unavailable", http.StatusTooManyRequests)
			return
		}
		reserved := true
		defer func() {
			if reserved {
				<-slots
			}
		}()
		socket, err := upgrade(w, r, RemoteStreamSubprotocol, MaxBinaryFrame)
		if err != nil || socket == nil {
			if socket != nil {
				_ = socket.Close()
			}
			return
		}
		// Read exactly one bounded selector before the inner TLS handshake.
		// This is untrusted metadata, never a grant, credential or proof.
		selection, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		frame, err := socket.ReadFrame(selection, MaxResumeSelectorBytes)
		cancel()
		if err != nil {
			_ = socket.Close()
			return
		}
		offered, err := decodeResumeSelector(frame)
		if err != nil {
			_ = socket.Close()
			return
		}
		stream, err := OpenBinaryStream(r.Context(), socket)
		if err != nil {
			return
		}
		defer stream.Close()
		session, err := g.AcceptResume(r.Context(), stream, offered)
		if err != nil {
			return
		}
		defer session.Close()
		if session.confirmAdmission() != nil {
			return
		}
		// The admission slots protect the pre-authentication phase only.
		<-slots
		reserved = false
		serve(session)
	}), nil
}

func validResumeUpgrade(r *http.Request, audience string) bool {
	if r == nil || r.URL == nil || r.Method != http.MethodGet ||
		r.URL.Path != RemoteStreamPath || r.URL.RawPath != "" ||
		r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.Fragment != "" ||
		len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != audience ||
		len(r.Header.Values("Sec-WebSocket-Protocol")) != 1 ||
		r.Header.Get("Sec-WebSocket-Protocol") != RemoteStreamSubprotocol ||
		len(r.Header.Values("Sec-WebSocket-Version")) != 1 ||
		r.Header.Get("Sec-WebSocket-Version") != "13" ||
		len(r.Header.Values("Sec-WebSocket-Key")) != 1 ||
		r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		return false
	}
	hasToken := func(header, token string) bool {
		for _, value := range r.Header.Values(header) {
			for _, item := range strings.Split(value, ",") {
				if strings.EqualFold(strings.TrimSpace(item), token) {
					return true
				}
			}
		}
		return false
	}
	if !hasToken("Connection", "upgrade") || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if len(key) != 24 {
		return false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	return err == nil && len(raw) == 16 && base64.StdEncoding.EncodeToString(raw) == key
}

// Exact JSON object, no duplicate or unknown fields, no trailing input.
// The peer context is reconstructed and verified again by AcceptResume.
func decodeResumeSelector(frame []byte) (ChannelContext, error) {
	if len(frame) == 0 || len(frame) > MaxResumeSelectorBytes {
		return ChannelContext{}, ErrRemoteAdmission
	}
	decoder := json.NewDecoder(bytes.NewReader(frame))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return ChannelContext{}, ErrRemoteAdmission
	}
	var c ChannelContext
	fields := map[string]any{
		"audience": &c.Audience, "host_id": &c.HostID, "device_id": &c.DeviceID,
		"url": &c.URL, "sequence": &c.Sequence, "purpose": &c.Purpose,
		"client_nonce": &c.ClientNonce, "scope": &c.Scope,
	}
	for decoder.More() {
		name, err := decoder.Token()
		key, ok := name.(string)
		field, exists := fields[key]
		if err != nil || !ok || !exists || decoder.Decode(field) != nil {
			return ChannelContext{}, ErrRemoteAdmission
		}
		delete(fields, key)
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 0 || c.Purpose != PeerResume ||
		!validHostID(c.HostID) || !validHostID(c.DeviceID) || !validRegistryToken(c.ClientNonce) ||
		len(c.Audience) > 261 || !peerAudience.MatchString(c.Audience) ||
		ValidateQuickTunnelURL(c.URL) != nil || c.Sequence == 0 || c.Sequence > (1<<53)-1 ||
		!deviceScope.MatchString(c.Scope) {
		return ChannelContext{}, ErrRemoteAdmission
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ChannelContext{}, ErrRemoteAdmission
	}
	return c, nil
}
