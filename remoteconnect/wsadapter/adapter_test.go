package wsadapter

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/remoteconnect"
	"github.com/coder/websocket"
)

const testOrigin = "https://connect.example.org"

func testServer(t *testing.T, serve func(remoteconnect.BinarySocket, context.Context)) *httptest.Server {
	t.Helper()
	upgrade, err := Upgrade(testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := upgrade(w, r, remoteconnect.RemoteStreamSubprotocol, remoteconnect.MaxBinaryFrame)
		if err != nil {
			return
		}
		defer s.Close()
		serve(s, r.Context())
	}))
	t.Cleanup(server.Close)
	return server
}

func dial(t *testing.T, server *httptest.Server, origin, protocol string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{
		HTTPHeader:   http.Header{"Origin": []string{origin}},
		Subprotocols: []string{protocol},
	})
}

func TestRejectOriginAndProtocol(t *testing.T) {
	server := testServer(t, func(_ remoteconnect.BinarySocket, _ context.Context) {
		t.Error("unexpected upgrade")
	})
	for _, tc := range []struct{ origin, protocol string }{
		{"https://other.example.org", remoteconnect.RemoteStreamSubprotocol},
		{testOrigin, "other"},
		{"", remoteconnect.RemoteStreamSubprotocol},
	} {
		c, res, err := dial(t, server, tc.origin, tc.protocol)
		if c != nil {
			_ = c.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected forbidden upgrade, got %v", err)
		}
	}
}

func TestBinaryRoundTripAndDynamicLimit(t *testing.T) {
	server := testServer(t, func(s remoteconnect.BinarySocket, ctx context.Context) {
		for _, limit := range []int{remoteconnect.MaxResumeSelectorBytes, remoteconnect.MaxBinaryFrame} {
			frame, err := s.ReadFrame(ctx, limit)
			if err != nil {
				t.Error(err)
				return
			}
			if err := s.WriteFrame(ctx, frame); err != nil {
				t.Error(err)
				return
			}
		}
	})
	c, _, err := dial(t, server, testOrigin, remoteconnect.RemoteStreamSubprotocol)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, size := range []int{remoteconnect.MaxResumeSelectorBytes, remoteconnect.MaxBinaryFrame} {
		want := bytes.Repeat([]byte{42}, size)
		if err := c.Write(ctx, websocket.MessageBinary, want); err != nil {
			t.Fatal(err)
		}
		kind, got, err := c.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || !bytes.Equal(want, got) {
			t.Fatalf("binary echo mismatch at %d: %v", size, err)
		}
	}
}

func TestRejectTextEmptyAndOversize(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind websocket.MessageType
		size int
	}{
		{"text", websocket.MessageText, 1},
		{"empty", websocket.MessageBinary, 0},
		{"oversize", websocket.MessageBinary, remoteconnect.MaxResumeSelectorBytes + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := make(chan error, 1)
			server := testServer(t, func(s remoteconnect.BinarySocket, ctx context.Context) {
				_, err := s.ReadFrame(ctx, remoteconnect.MaxResumeSelectorBytes)
				result <- err
			})
			c, _, err := dial(t, server, testOrigin, remoteconnect.RemoteStreamSubprotocol)
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = c.Write(ctx, tc.kind, bytes.Repeat([]byte{65}, tc.size))
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("invalid message accepted")
				}
			case <-ctx.Done():
				t.Fatal("invalid message did not terminate read")
			}
		})
	}
}

func TestCancelInterruptsBlockedRead(t *testing.T) {
	result := make(chan error, 1)
	server := testServer(t, func(s remoteconnect.BinarySocket, ctx context.Context) {
		run, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		_, err := s.ReadFrame(run, remoteconnect.MaxBinaryFrame)
		result <- err
	})
	c, _, err := dial(t, server, testOrigin, remoteconnect.RemoteStreamSubprotocol)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled read succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked read did not cancel")
	}
}
