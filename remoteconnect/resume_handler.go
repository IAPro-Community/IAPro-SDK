package remoteconnect

import (
	"bytes"
	"context"
	"crypto/ed25519"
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
	return g.streamHandler(upgrade, serve, nil)
}

// PairingAndResumeHandler shares the HTTP/WebSocket boundary without exposing
// a product session during initial pairing. Owner approval is a trusted local
// port; the caller handles discovery reconciliation from the durable ledger.
func (g *SessionGate) PairingAndResumeHandler(upgrade BinaryUpgrade, serve func(*RemoteSession), approve OwnerPairingApproval) (http.Handler, error) {
	if approve == nil {
		return nil, ErrRemoteAdmission
	}
	return g.streamHandler(upgrade, serve, approve)
}

func (g *SessionGate) streamHandler(upgrade BinaryUpgrade, serve func(*RemoteSession), approve OwnerPairingApproval) (http.Handler, error) {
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
		var pair pairingSelector
		if err != nil && approve != nil {
			pair, err = decodePairingSelector(frame)
		}
		if err != nil {
			_ = socket.Close()
			return
		}
		stream, err := OpenBinaryStream(r.Context(), socket)
		if err != nil {
			return
		}
		defer stream.Close()
		if pair.offerID != "" {
			// No call to serve and no resume admission acknowledgement.
			_, _ = g.AcceptPairing(r.Context(), stream, pair.offerID, pair.deviceKey, pair.context, approve)
			return
		}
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
	var c ChannelContext
	if err := decodeSelectorFields(frame, selectorFields(&c)); err != nil || !validSelectorContext(c, PeerResume) {
		return ChannelContext{}, ErrRemoteAdmission
	}
	return c, nil
}

type pairingSelector struct {
	context   ChannelContext
	offerID   string
	deviceKey ed25519.PublicKey
}

func decodePairingSelector(frame []byte) (pairingSelector, error) {
	var p pairingSelector
	var publicKey string
	fields := selectorFields(&p.context)
	fields["offer_id"] = &p.offerID
	fields["device_public_key"] = &publicKey
	if err := decodeSelectorFields(frame, fields); err != nil ||
		!validSelectorContext(p.context, PeerPair) || !validRegistryToken(p.offerID) ||
		!validRegistryToken(publicKey) {
		return pairingSelector{}, ErrRemoteAdmission
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(publicKey)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return pairingSelector{}, ErrRemoteAdmission
	}
	p.deviceKey = ed25519.PublicKey(raw)
	id, err := DeviceID(p.context.HostID, p.deviceKey)
	if err != nil || id != p.context.DeviceID {
		return pairingSelector{}, ErrRemoteAdmission
	}
	return p, nil
}

func selectorFields(c *ChannelContext) map[string]any {
	return map[string]any{
		"audience": &c.Audience, "host_id": &c.HostID, "device_id": &c.DeviceID,
		"url": &c.URL, "sequence": &c.Sequence, "purpose": &c.Purpose,
		"client_nonce": &c.ClientNonce, "scope": &c.Scope,
	}
}

func validSelectorContext(c ChannelContext, purpose string) bool {
	return c.Purpose == purpose && validHostID(c.HostID) && validHostID(c.DeviceID) &&
		validRegistryToken(c.ClientNonce) && len(c.Audience) <= 261 && peerAudience.MatchString(c.Audience) &&
		ValidateQuickTunnelURL(c.URL) == nil && c.Sequence > 0 && c.Sequence <= (1<<53)-1 &&
		deviceScope.MatchString(c.Scope)
}

func decodeSelectorFields(frame []byte, fields map[string]any) error {
	if len(frame) == 0 || len(frame) > MaxResumeSelectorBytes {
		return ErrRemoteAdmission
	}
	decoder := json.NewDecoder(bytes.NewReader(frame))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return ErrRemoteAdmission
	}
	for decoder.More() {
		name, err := decoder.Token()
		key, ok := name.(string)
		field, exists := fields[key]
		if err != nil || !ok || !exists || decoder.Decode(field) != nil {
			return ErrRemoteAdmission
		}
		delete(fields, key)
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 0 {
		return ErrRemoteAdmission
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrRemoteAdmission
	}
	return nil
}
