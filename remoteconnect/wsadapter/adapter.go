// Package wsadapter supplies the native RFC 6455 transport for Remote Connect.
// It does not authenticate devices or expose product operations.
package wsadapter

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/remoteconnect"
	"github.com/coder/websocket"
)

const writeTimeout = 10 * time.Second

// Upgrade returns a transport bound to one explicit HTTPS launcher origin.
// The caller must still mount it through SessionGate's handler and rate limit
// requests at the host boundary. No wildcard, cookie or proxy authorization.
func Upgrade(origin string) (remoteconnect.BinaryUpgrade, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Port() != "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || u.String() != origin {
		return nil, remoteconnect.ErrRemoteAdmission
	}
	return func(w http.ResponseWriter, r *http.Request, protocol string, maxBytes int) (remoteconnect.BinarySocket, error) {
		if r == nil || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != origin ||
			len(r.Header.Values("Sec-WebSocket-Protocol")) != 1 ||
			r.Header.Get("Sec-WebSocket-Protocol") != protocol ||
			protocol != remoteconnect.RemoteStreamSubprotocol || maxBytes != remoteconnect.MaxBinaryFrame {
			http.Error(w, "remote connection unavailable", http.StatusForbidden)
			return nil, remoteconnect.ErrRemoteAdmission
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			OriginPatterns:  []string{u.Host},
			Subprotocols:    []string{protocol},
			CompressionMode: websocket.CompressionDisabled,
		})
		if err != nil {
			return nil, remoteconnect.ErrBinaryStream
		}
		if c.Subprotocol() != protocol {
			_ = c.CloseNow()
			return nil, remoteconnect.ErrBinaryStream
		}
		c.SetReadLimit(int64(maxBytes))
		return &binarySocket{conn: c, maxBytes: maxBytes}, nil
	}, nil
}

type binarySocket struct {
	conn     *websocket.Conn
	maxBytes int
}

// Only one reader may call ReadFrame at a time. The pre-TLS selector has a
// smaller limit than subsequent messages; enforce it before reading payload.
func (s *binarySocket) ReadFrame(ctx context.Context, maxBytes int) ([]byte, error) {
	if ctx == nil || ctx.Err() != nil || maxBytes <= 0 || maxBytes > s.maxBytes {
		_ = s.Close()
		return nil, remoteconnect.ErrBinaryStream
	}
	s.conn.SetReadLimit(int64(maxBytes))
	kind, reader, err := s.conn.Reader(ctx)
	if err != nil || kind != websocket.MessageBinary {
		_ = s.Close()
		return nil, remoteconnect.ErrBinaryStream
	}
	frame, err := io.ReadAll(io.LimitReader(reader, int64(maxBytes)+1))
	if err != nil || len(frame) == 0 || len(frame) > maxBytes {
		_ = s.Close()
		return nil, remoteconnect.ErrBinaryStream
	}
	return frame, nil
}

// Bound slow writes even when the connection context has no deadline.
func (s *binarySocket) WriteFrame(ctx context.Context, frame []byte) error {
	if ctx == nil || ctx.Err() != nil || len(frame) == 0 || len(frame) > s.maxBytes {
		_ = s.Close()
		return remoteconnect.ErrBinaryStream
	}
	run, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	if err := s.conn.Write(run, websocket.MessageBinary, frame); err != nil {
		_ = s.Close()
		return remoteconnect.ErrBinaryStream
	}
	return nil
}

func (s *binarySocket) Close() error { return s.conn.CloseNow() }

var _ remoteconnect.BinarySocket = (*binarySocket)(nil)
