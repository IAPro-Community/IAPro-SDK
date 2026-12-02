package remoteconnect

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
)

const MaxBinaryFrame = 16 * 1024

var ErrBinaryStream = errors.New("remote binary stream unavailable or invalid")

// BinarySocket is the transport port for an established binary WebSocket.
// ReadFrame must enforce maxBytes before allocating a message and reject text,
// compressed or oversized messages. Returned bytes are owned by the caller.
// One reader and one writer may run concurrently. Close must promptly unblock
// both calls, and context cancellation must interrupt outstanding I/O.
// Implementations must not redirect, reconnect or authenticate on their own.
type BinarySocket interface {
	ReadFrame(ctx context.Context, maxBytes int) ([]byte, error)
	WriteFrame(ctx context.Context, frame []byte) error
	Close() error
}

// BinaryStream adapts message boundaries to the ordered stream required by TLS.
// net.Pipe provides bounded handoff, deadlines and partial read/write semantics.
// There is no unbounded queue. A successful Write means bytes were accepted
// by the stream, not delivered to the peer; Close may discard in-flight data.
// Any transport error closes both directions. A failed TLS operation should
// close the stream rather than reuse it.
type BinaryStream struct {
	net.Conn
	socket BinarySocket
	pump   net.Conn
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
}

// OpenBinaryStream takes ownership of an already established socket. The
// supplied context must cover its whole lifetime, not only the handshake.
func OpenBinaryStream(ctx context.Context, socket BinarySocket) (*BinaryStream, error) {
	if ctx == nil || socket == nil {
		return nil, ErrBinaryStream
	}
	if ctx.Err() != nil {
		_ = socket.Close()
		return nil, ErrBinaryStream
	}
	run, cancel := context.WithCancel(ctx)
	client, pump := net.Pipe()
	s := &BinaryStream{Conn: client, socket: socket, pump: pump, cancel: cancel, done: make(chan struct{})}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		defer s.Close()
		for {
			frame, err := socket.ReadFrame(run, MaxBinaryFrame)
			if err != nil || len(frame) == 0 || len(frame) > MaxBinaryFrame {
				return
			}
			if _, err := pump.Write(frame); err != nil {
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		defer s.Close()
		buf := make([]byte, MaxBinaryFrame)
		for {
			n, err := pump.Read(buf)
			if n > 0 {
				// WriteFrame must not retain this buffer after returning.
				if writeErr := socket.WriteFrame(run, buf[:n]); writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		<-run.Done()
		_ = s.Close()
		workers.Wait()
		close(s.done)
	}()
	return s, nil
}

// Done closes after both transport pumps have settled.
func (s *BinaryStream) Done() <-chan struct{} { return s.done }

func (s *BinaryStream) Close() error {
	s.once.Do(func() {
		s.cancel()
		_ = s.Conn.Close()
		_ = s.pump.Close()
		_ = s.socket.Close()
	})
	return nil
}

var _ net.Conn = (*BinaryStream)(nil)
var _ io.Closer = (*BinaryStream)(nil)
