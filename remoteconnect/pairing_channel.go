package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"time"
)

const (
	pairingLocalAck = "iapro.remoteconnect.pairing-local-approved.v1\n"
	pairingReceipt  = "iapro.remoteconnect.pairing-received.v1\n"
)

// OwnerPairingApproval is a trusted LOCAL UI port. Return a local device
// label only after the owner has compared codes and approved the exact scope.
// Never use an automatic approval, remote request or code alone as consent.
// The callback must honor cancellation and never retain the approval secret.
type OwnerPairingApproval func(context.Context, PairingApproval) (label string, approved bool)

func pairingCode(conn *tls.Conn, offerID string) (string, error) {
	state := conn.ConnectionState()
	material, err := state.ExportKeyingMaterial("EXPORTER-IAPro-RemoteConnect-Pairing-v1", []byte(offerID), 32)
	if err != nil {
		return "", ErrPairing
	}
	defer clear(material)
	return pairingApprovalCode(material)
}

// AcceptPairing owns a restricted connection until close. The offered ID and
// candidate key are untrusted routing metadata, not a preexisting grant. TLS
// proves key possession; the offer secret is read ONLY inside the bound TLS
// channel. No application handler or RemoteSession is exposed here.
// The caller must enforce outer origin, request limits and local approval UI.
// Returns the locally persisted grant (even if the acknowledgement is lost).
// Registry authorization is a separate step; this method does not issue a
// reader token or enable registry access. Reconcile a lost ack explicitly.
func (g *SessionGate) AcceptPairing(ctx context.Context, stream net.Conn, offerID string, candidate ed25519.PublicKey, offered ChannelContext, approve OwnerPairingApproval) (DeviceGrant, error) {
	if stream == nil {
		return DeviceGrant{}, ErrPairing
	}
	defer stream.Close()
	if ctx == nil || ctx.Err() != nil || !validRegistryToken(offerID) || approve == nil {
		return DeviceGrant{}, ErrPairing
	}
	store, ok := g.store.(PairingGrantStore)
	if !ok {
		return DeviceGrant{}, ErrPairing
	}
	key := append(ed25519.PublicKey(nil), candidate...)
	g.mu.Lock()
	offer, exists := g.offers[offerID]
	now := time.Now()
	if g.closed || !exists || offer.expires <= now.Unix() || offer.endpoint != g.endpoint ||
		len(g.pending)+len(g.sessions) >= MaxLiveRemoteChannels {
		g.mu.Unlock()
		return DeviceGrant{}, ErrPairing
	}
	for p := range g.pending {
		if p.offerID == offerID {
			g.mu.Unlock()
			return DeviceGrant{}, ErrPairing
		}
	}
	expected, err := verifyPairingCandidate(offer.endpoint, g.hostKey, key, g.audience, offer.scope, offered.ClientNonce, now)
	if err != nil || expected != offered {
		g.mu.Unlock()
		return DeviceGrant{}, ErrPairing
	}
	run, cancel := context.WithDeadline(ctx, time.Unix(offer.expires, 0))
	defer cancel()
	pending := &pendingChannel{deviceID: expected.DeviceID, offerID: offerID, stream: stream, cancel: cancel}
	g.pending[pending] = struct{}{}
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.pending, pending)
		g.mu.Unlock()
	}()
	stop := context.AfterFunc(run, func() { _ = stream.Close() })
	defer stop()

	handshake, endHandshake := context.WithTimeout(run, 2*peerTLSHandshakeTimeout)
	conn, err := g.identity.AcceptPeerTLS(handshake, stream, key)
	if err != nil || BindPeerTLS(handshake, conn, offer.endpoint, g.hostKey, key, expected, true, time.Now()) != nil {
		endHandshake()
		return DeviceGrant{}, ErrPairing
	}
	endHandshake()

	// The client generates and retains its own random reader credential.
	// Only its SHA-256 digest is sent to the host, inside TLS.
	var payload [86]byte
	defer clear(payload[:])
	if conn.SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		return DeviceGrant{}, ErrPairing
	}
	if _, err := io.ReadFull(conn, payload[:]); err != nil {
		return DeviceGrant{}, ErrPairing
	}
	secret, readerHash := string(payload[:43]), string(payload[43:])
	if !validRegistryToken(readerHash) || readerHash == base64.RawURLEncoding.EncodeToString(offer.digest[:]) ||
		conn.SetReadDeadline(time.Time{}) != nil {
		return DeviceGrant{}, ErrPairing
	}
	expiry, err := g.consumePairingOffer(offerID, secret, offer.endpoint, offer.scope)
	if err != nil || run.Err() != nil {
		return DeviceGrant{}, ErrPairing
	}
	code, err := pairingCode(conn, offerID)
	if err != nil {
		return DeviceGrant{}, ErrPairing
	}
	approval := PairingApproval{OfferID: offerID, DeviceID: expected.DeviceID,
		DevicePublicKey: base64.RawURLEncoding.EncodeToString(key), Scope: offer.scope,
		ComparisonCode: code, ExpiresAt: expiry}
	label, approved := approve(run, approval)
	if !approved || run.Err() != nil {
		return DeviceGrant{}, ErrPairing
	}
	grant, err := NewDeviceGrant(expected.HostID, key, readerHash, offer.scope, label, time.Now())
	if err != nil {
		return DeviceGrant{}, ErrPairing
	}

	g.mu.Lock()
	if g.closed || run.Err() != nil || g.endpoint != offer.endpoint ||
		VerifyEndpoint(offer.endpoint, g.hostKey, time.Now()) != nil || time.Now().Unix() >= expiry {
		g.mu.Unlock()
		return DeviceGrant{}, ErrPairing
	}
	persist, endPersist := context.WithTimeout(run, remoteEffectTimeout)
	err = store.Enroll(persist, grant)
	endPersist()
	if err != nil {
		// Do not assume a failed response means the write did not commit.
		g.closeLocked()
		g.mu.Unlock()
		return DeviceGrant{}, ErrPairing
	}
	g.mu.Unlock()
	g.notifyChanged()
	if conn.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
		return grant, ErrPairing
	}
	n, err := io.WriteString(conn, pairingLocalAck)
	if err != nil || n != len(pairingLocalAck) || run.Err() != nil {
		return grant, ErrPairing
	}
	// A BinaryStream Write may only enqueue ciphertext. Keep the channel
	// alive until the client proves it actually received the approval ack.
	// A missing receipt is ambiguous; the durable grant is NOT rolled back.
	if conn.SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		return grant, ErrPairing
	}
	var receipt [len(pairingReceipt)]byte
	if _, err := io.ReadFull(conn, receipt[:]); err != nil || string(receipt[:]) != pairingReceipt || run.Err() != nil {
		return grant, ErrPairing
	}
	return grant, nil
}

// CompletePairingClient runs only on a verified, context-bound pairing TLS
// connection. The caller supplies an independently trusted QR offer and a
// freshly generated reader digest (retain the raw token locally). Display the
// code to the user, who must compare it with the local owner UI. A success
// means local grant persistence only, not registry availability or admission.
// No product traffic is allowed on this restricted connection.
func CompletePairingClient(ctx context.Context, conn *tls.Conn, offerID, secret, readerHash string, display func(string)) error {
	if conn == nil {
		return ErrPairing
	}
	defer conn.NetConn().Close()
	if ctx == nil || ctx.Err() != nil || !validRegistryToken(offerID) ||
		!validRegistryToken(secret) || !validRegistryToken(readerHash) || display == nil {
		return ErrPairing
	}
	state := conn.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != peerTLSProtocol || state.DidResume {
		return ErrPairing
	}
	run, cancel := context.WithTimeout(ctx, PairingOfferTTL)
	defer cancel()
	stop := context.AfterFunc(run, func() { _ = conn.NetConn().Close() })
	defer stop()
	code, err := pairingCode(conn, offerID)
	if err != nil {
		return ErrPairing
	}
	if conn.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
		return ErrPairing
	}
	n, err := io.WriteString(conn, secret+readerHash)
	if err != nil || n != 86 || conn.SetWriteDeadline(time.Time{}) != nil {
		return ErrPairing
	}
	display(code)
	var ack [len(pairingLocalAck)]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil || string(ack[:]) != pairingLocalAck || run.Err() != nil {
		return ErrPairing
	}
	// The authenticated ack already proves local persistence. A receipt
	// lets the host observe delivery before it closes a buffered stream.
	// Best-effort bounded delivery is not another authorization gate: a lost
	// receipt cannot undo the locally persisted grant. Never accept further
	// application data on this pairing channel.
	if conn.SetWriteDeadline(time.Now().Add(5*time.Second)) == nil {
		n, err = io.WriteString(conn, pairingReceipt)
		if err == nil && n == len(pairingReceipt) && conn.SetReadDeadline(time.Now().Add(5*time.Second)) == nil {
			var extra [1]byte
			if n, _ := conn.Read(extra[:]); n != 0 {
				return ErrPairing
			}
		}
	}
	if run.Err() != nil {
		return ErrPairing
	}
	return nil
}
