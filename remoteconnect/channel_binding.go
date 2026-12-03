package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"time"
)

var ErrChannelBinding = errors.New("remote TLS context binding failed")

// ChannelContext is independently reconstructed from a currently verified
// endpoint, pinned identities, trusted product origin and host-approved scope.
// It is not an authorization. Never accept a scope or pin just because it
// was supplied by a peer. Pairing and resume must use distinct purposes.
type ChannelContext struct {
	PeerContext
	Scope string `json:"scope"`
}

// BindPeerTLS confirms the same application context on both sides of an
// already mutually authenticated TLS 1.3 stream. The caller exclusively owns
// the TLS connection until this exchange completes. No application message,
// credentials or privileged effects are permitted beforehand. The host must
// recheck the local grant, scope, owner approval and tunnel generation before
// admission and enforce revocation for the lifetime of the connection.
//
// The exchange uses RFC 8446 exporters with distinct direction labels, not
// an independent cryptographic record layer. Context confirmation is valid
// only on this connection and is never a transferable session credential.
func BindPeerTLS(ctx context.Context, conn *tls.Conn, endpoint Endpoint, hostKey, deviceKey ed25519.PublicKey, expected ChannelContext, server bool, now time.Time) error {
	if conn == nil {
		return ErrChannelBinding
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.NetConn().Close()
		}
	}()
	if ctx == nil || ctx.Err() != nil {
		return ErrChannelBinding
	}
	reconstructed, err := NewPeerContext(endpoint, hostKey, deviceKey, expected.Audience, expected.Purpose, expected.ClientNonce, now)
	if err != nil || reconstructed != expected.PeerContext || !deviceScope.MatchString(expected.Scope) {
		return ErrChannelBinding
	}
	peer := hostKey
	if server {
		peer = deviceKey
	}
	state := conn.ConnectionState()
	if !state.HandshakeComplete || verifyPeerTLS(state, peer, server, now) != nil {
		return ErrChannelBinding
	}
	// All string fields are validated ASCII tokens/origins. The decimal
	// sequence and signed endpoint signature fix the exact discovery record.
	binding := []byte(fmt.Sprintf("iapro.remoteconnect.channel-context.v1\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s\n",
		expected.Audience, expected.HostID, expected.DeviceID, expected.URL, expected.Sequence,
		expected.Purpose, expected.ClientNonce, expected.Scope, endpoint.Signature))
	clientProof, err := state.ExportKeyingMaterial("EXPORTER-IAPro-RemoteConnect-Client-v1", binding, 32)
	if err != nil {
		return ErrChannelBinding
	}
	defer clear(clientProof)
	serverProof, err := state.ExportKeyingMaterial("EXPORTER-IAPro-RemoteConnect-Server-v1", binding, 32)
	if err != nil {
		return ErrChannelBinding
	}
	defer clear(serverProof)
	deadline := time.Now().Add(peerTLSHandshakeTimeout)
	if limit, exists := ctx.Deadline(); exists && limit.Before(deadline) {
		deadline = limit
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return ErrChannelBinding
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.NetConn().Close() })
	defer stop()
	readProof := func(expected []byte) bool {
		var got [32]byte
		_, err := io.ReadFull(conn, got[:])
		defer clear(got[:])
		return err == nil && subtle.ConstantTimeCompare(got[:], expected) == 1
	}
	writeProof := func(proof []byte) bool {
		n, err := conn.Write(proof)
		return err == nil && n == len(proof)
	}
	if server {
		if !readProof(clientProof) || !writeProof(serverProof) {
			return ErrChannelBinding
		}
	} else if !writeProof(clientProof) || !readProof(serverProof) {
		return ErrChannelBinding
	}
	if !stop() || ctx.Err() != nil || conn.SetDeadline(time.Time{}) != nil {
		return ErrChannelBinding
	}
	ok = true
	return nil
}
