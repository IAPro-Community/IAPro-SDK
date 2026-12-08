package remoteconnect

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestDialAuthorizedResumeEndToEnd(t *testing.T) {
	f := newGateFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	done := make(chan error, 1)
	release := make(chan struct{})
	defer close(release)
	go func() {
		session, err := f.gate.AcceptResume(ctx, a, f.binding)
		if err == nil {
			defer session.Close()
			err = session.confirmAdmission()
		}
		done <- err
		// Keep the admitted channel alive while the client finishes its
		// acknowledgement read and clears the handshake deadline.
		if err == nil {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}()
	conn, err := DialAuthorizedResume(ctx, b, ClientPeerConfig{
		Endpoint: f.endpoint, HostKey: f.hostKey, Signer: f.deviceKey,
		Context: f.binding, MinSequence: f.endpoint.Sequence,
	})
	if err != nil || conn == nil {
		t.Fatalf("client admission failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDialAuthorizedResumeRejectsStaleSequenceBeforeIO(t *testing.T) {
	f := newGateFixture(t)
	a, b := net.Pipe()
	defer b.Close()
	conn, err := DialAuthorizedResume(context.Background(), a, ClientPeerConfig{
		Endpoint: f.endpoint, HostKey: f.hostKey, Signer: f.deviceKey,
		Context: f.binding, MinSequence: f.endpoint.Sequence + 1,
	})
	if err == nil || conn != nil {
		t.Fatal("stale endpoint admitted")
	}
	_ = b.SetReadDeadline(time.Now().Add(time.Second))
	if n, err := b.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatal("invalid stream not closed")
	}
}
