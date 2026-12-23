package remoteconnect

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"time"
)

const resumeAdmissionTimeout = 5 * time.Second

// A fixed acknowledgement is sent inside the already bound TLS channel,
// only after the host's current local grant has been admitted. It is not a
// credential and must not be accepted outside that connection.
const resumeAdmissionAck = "iapro.remoteconnect.admitted.v1\n"

// AwaitResumeAdmission completes the client side of ResumeHandler. Call
// exactly once, after successful DialPeerTLS and BindPeerTLS, before any
// application message. A TLS handshake or context binding alone does not
// establish product authorization.
func AwaitResumeAdmission(ctx context.Context, conn *tls.Conn) error {
	if conn == nil {
		return ErrRemoteAdmission
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.NetConn().Close()
		}
	}()
	if ctx == nil || ctx.Err() != nil {
		return ErrRemoteAdmission
	}
	state := conn.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 ||
		state.NegotiatedProtocol != peerTLSProtocol || state.DidResume {
		return ErrRemoteAdmission
	}
	deadline := time.Now().Add(resumeAdmissionTimeout)
	if limit, exists := ctx.Deadline(); exists && limit.Before(deadline) {
		deadline = limit
	}
	if conn.SetReadDeadline(deadline) != nil {
		return ErrRemoteAdmission
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.NetConn().Close() })
	defer stop()
	var got [len(resumeAdmissionAck)]byte
	if _, err := io.ReadFull(conn, got[:]); err != nil || !bytes.Equal(got[:], []byte(resumeAdmissionAck)) {
		return ErrRemoteAdmission
	}
	if !stop() || ctx.Err() != nil || conn.SetReadDeadline(time.Time{}) != nil {
		return ErrRemoteAdmission
	}
	ok = true
	return nil
}

// Only the trusted ResumeHandler calls this once, after AcceptResume
// succeeded. A concurrent revoke closes the stream; a successful ack does
// not replace the per-effect authorization check.
func (s *RemoteSession) confirmAdmission() error {
	if s.ctx.Err() != nil || s.channel.SetWriteDeadline(time.Now().Add(resumeAdmissionTimeout)) != nil {
		s.Close()
		return ErrRemoteAdmission
	}
	n, err := io.WriteString(s.channel, resumeAdmissionAck)
	if err != nil || n != len(resumeAdmissionAck) || s.ctx.Err() != nil ||
		s.channel.SetWriteDeadline(time.Time{}) != nil {
		s.Close()
		return ErrRemoteAdmission
	}
	return nil
}
