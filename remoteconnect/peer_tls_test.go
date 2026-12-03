package remoteconnect

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func tlsFixtureKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, key
}

type tlsResult struct {
	conn *tls.Conn
	err  error
}

func peerTLSPair(t *testing.T, hostKey, deviceKey ed25519.PrivateKey, hostPin, devicePin ed25519.PublicKey) (tlsResult, tlsResult) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	host := make(chan tlsResult, 1)
	go func() {
		conn, err := (&HostIdentity{key: hostKey}).AcceptPeerTLS(ctx, a, devicePin)
		host <- tlsResult{conn, err}
	}()
	client, err := DialPeerTLS(ctx, b, deviceKey, hostPin)
	return <-host, tlsResult{client, err}
}

func TestPeerTLSMutualPinsAndEncryptedStream(t *testing.T) {
	hostPub, hostKey := tlsFixtureKey(t)
	devicePub, deviceKey := tlsFixtureKey(t)
	host, client := peerTLSPair(t, hostKey, deviceKey, hostPub, devicePub)
	if host.err != nil || client.err != nil {
		t.Fatalf("handshake failed: host=%v client=%v", host.err, client.err)
	}
	for _, conn := range []*tls.Conn{host.conn, client.conn} {
		state := conn.ConnectionState()
		if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != peerTLSProtocol || state.DidResume {
			t.Fatal("unexpected TLS state")
		}
	}
	// Standard TLS exporter establishes that both peers share this handshake.
	// Product admission must bind its own context and recheck live grants.
	a, b := host.conn.ConnectionState(), client.conn.ConnectionState()
	first, err := a.ExportKeyingMaterial("EXPORTER-IAPro-test", []byte("fixture"), 32)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.ExportKeyingMaterial("EXPORTER-IAPro-test", []byte("fixture"), 32)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatal("TLS exporter mismatch")
	}
	_ = host.conn.SetDeadline(time.Now().Add(time.Second))
	_ = client.conn.SetDeadline(time.Now().Add(time.Second))
	message := []byte("synthetic request")
	written := make(chan error, 1)
	go func() { _, err := client.conn.Write(message); written <- err }()
	got := make([]byte, len(message))
	if _, err := io.ReadFull(host.conn, got); err != nil || !bytes.Equal(message, got) {
		t.Fatalf("TLS stream mismatch: %v", err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
}

func TestPeerTLSRejectsWrongPins(t *testing.T) {
	hostPub, hostKey := tlsFixtureKey(t)
	devicePub, deviceKey := tlsFixtureKey(t)
	other, _ := tlsFixtureKey(t)
	for _, tc := range []struct {
		name               string
		hostPin, devicePin ed25519.PublicKey
		checkHost          bool
	}{{"wrong host", other, devicePub, false}, {"wrong device", hostPub, other, true}} {
		t.Run(tc.name, func(t *testing.T) {
			host, client := peerTLSPair(t, hostKey, deviceKey, tc.hostPin, tc.devicePin)
			if tc.checkHost {
				if !errors.Is(host.err, ErrPeerTLS) || host.conn != nil {
					t.Fatal("wrong device accepted")
				}
			} else if !errors.Is(client.err, ErrPeerTLS) || client.conn != nil {
				t.Fatal("wrong host accepted")
			}
		})
	}
}

func TestPeerTLSRejectsCanceledOrInvalidIdentity(t *testing.T) {
	pub, key := tlsFixtureKey(t)
	other, _ := tlsFixtureKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx context.Context
		key ed25519.PrivateKey
		pin ed25519.PublicKey
	}{{ctx, key, other}, {context.Background(), nil, other}, {context.Background(), key, nil}, {context.Background(), key, pub}} {
		a, b := net.Pipe()
		if conn, err := DialPeerTLS(tc.ctx, a, tc.key, tc.pin); !errors.Is(err, ErrPeerTLS) || conn != nil {
			t.Fatal("invalid identity accepted")
		}
		_ = b.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := b.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatal("failed admission did not close stream")
		}
		_ = b.Close()
	}
}

func TestPeerCertificatePreludeBoundsAndPin(t *testing.T) {
	pub, key := tlsFixtureKey(t)
	other, _ := tlsFixtureKey(t)
	now := time.Now()
	cert, err := peerTLSCertificate(key, true, now)
	if err != nil {
		t.Fatal(err)
	}
	var wire bytes.Buffer
	if err := writePeerCertificate(&wire, cert.Certificate[0]); err != nil {
		t.Fatal(err)
	}
	leaf, err := readPeerCertificate(&wire)
	if err != nil || wire.Len() != 0 || verifyPeerCertificate(leaf, pub, false, now) != nil {
		t.Fatal("valid certificate prelude rejected")
	}
	if verifyPeerCertificate(leaf, other, false, now) == nil ||
		verifyPeerCertificate(leaf, pub, true, now) == nil ||
		verifyPeerCertificate(leaf, pub, false, now.Add(48*time.Hour)) == nil {
		t.Fatal("wrong pin, role or expiry accepted")
	}
	for _, frame := range [][]byte{{}, {0, 0}, {0, 10, 1}, {0xff, 0xff}, {0, 1, 0}} {
		if _, err := readPeerCertificate(bytes.NewReader(frame)); !errors.Is(err, ErrPeerTLS) {
			t.Fatal("invalid prelude accepted")
		}
	}
}
