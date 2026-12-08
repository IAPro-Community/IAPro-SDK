package remoteconnect

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type fixtureBinarySocket struct {
	in, out chan []byte
	closed  chan struct{}
	once    sync.Once
}

func (s *fixtureBinarySocket) ReadFrame(ctx context.Context, max int) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.closed:
		return nil, io.EOF
	case frame := <-s.in:
		if len(frame) > max {
			return nil, ErrBinaryStream
		}
		return frame, nil
	}
}
func (s *fixtureBinarySocket) WriteFrame(ctx context.Context, frame []byte) error {
	if len(frame) > MaxBinaryFrame {
		return ErrBinaryStream
	}
	copyFrame := append([]byte(nil), frame...)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closed:
		return io.EOF
	case s.out <- copyFrame:
		return nil
	}
}
func (s *fixtureBinarySocket) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}
func binaryFixture() (*fixtureBinarySocket, *fixtureBinarySocket) {
	a, b := make(chan []byte), make(chan []byte)
	closed := make(chan struct{})
	// Close each side independently; test context coordinates lifetime.
	return &fixtureBinarySocket{in: a, out: b, closed: closed},
		&fixtureBinarySocket{in: b, out: a, closed: make(chan struct{})}
}

func TestBinaryStreamTLSAndFragmentation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, b := binaryFixture()
	hostStream, err := OpenBinaryStream(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer hostStream.Close()
	clientStream, err := OpenBinaryStream(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	defer clientStream.Close()
	hostPub, hostKey := tlsFixtureKey(t)
	devicePub, deviceKey := tlsFixtureKey(t)
	host := make(chan tlsResult, 1)
	go func() {
		conn, err := (&HostIdentity{key: hostKey}).AcceptPeerTLS(ctx, hostStream, devicePub)
		host <- tlsResult{conn, err}
	}()
	client, err := DialPeerTLS(ctx, clientStream, deviceKey, hostPub)
	if err != nil {
		t.Fatal(err)
	}
	server := <-host
	if server.err != nil {
		t.Fatal(server.err)
	}
	_ = client.SetDeadline(time.Now().Add(time.Second))
	_ = server.conn.SetDeadline(time.Now().Add(time.Second))
	payload := bytes.Repeat([]byte("fixture"), MaxBinaryFrame)
	written := make(chan error, 1)
	go func() { _, err := client.Write(payload); written <- err }()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(server.conn, got); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("fragmented stream mismatch: %v", err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
}

func TestBinaryStreamCancelAndOversizedFrame(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		a, b := binaryFixture()
		s, err := OpenBinaryStream(ctx, a)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if oversized {
			select {
			case b.out <- make([]byte, MaxBinaryFrame+1):
			case <-time.After(time.Second):
				cancel()
				t.Fatal("frame not read")
			}
		} else {
			cancel()
		}
		select {
		case <-s.Done():
		case <-time.After(time.Second):
			cancel()
			t.Fatal("pumps did not settle")
		}
		cancel()
		if _, err := s.Read(make([]byte, 1)); err == nil {
			t.Fatal("closed stream read succeeded")
		}
	}
}

func TestBinaryStreamReadDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, _ := binaryFixture()
	s, err := OpenBinaryStream(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	_, err = s.Read(make([]byte, 1))
	if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatalf("expected deadline error, got %v", err)
	}
}
