package remoteconnect

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestChannelBindingConfirmsContext(t *testing.T) {
	hostPub, hostKey := tlsFixtureKey(t)
	devicePub, deviceKey := tlsFixtureKey(t)
	now := time.Now()
	record, err := SignEndpoint(hostKey, "https://fixture.trycloudflare.com", 7, now, MaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := NewPeerContext(record, hostPub, devicePub, "https://connect.example.org", PeerResume, nonce, now)
	if err != nil {
		t.Fatal(err)
	}
	expected := ChannelContext{PeerContext: peer, Scope: "read"}
	for _, name := range []string{"same", "scope", "purpose", "audience", "sequence"} {
		t.Run(name, func(t *testing.T) {
			host, client := peerTLSPair(t, hostKey, deviceKey, hostPub, devicePub)
			if host.err != nil || client.err != nil {
				t.Fatalf("TLS setup: %v / %v", host.err, client.err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			clientContext := expected
			clientRecord := record
			switch name {
			case "scope":
				clientContext.Scope = "full"
			case "purpose":
				clientContext.Purpose = PeerPair
			case "audience":
				clientContext.Audience = "https://other.example.org"
			case "sequence":
				clientRecord, err = SignEndpoint(hostKey, record.URL, 8, now, MaxTTL)
				if err != nil {
					t.Fatal(err)
				}
				clientContext.Sequence = clientRecord.Sequence
			}
			result := make(chan error, 1)
			go func() {
				result <- BindPeerTLS(ctx, host.conn, record, hostPub, devicePub, expected, true, now)
			}()
			clientErr := BindPeerTLS(ctx, client.conn, clientRecord, hostPub, devicePub, clientContext, false, now)
			hostErr := <-result
			if name == "same" {
				if hostErr != nil || clientErr != nil {
					t.Fatalf("binding failed: %v / %v", hostErr, clientErr)
				}
			} else if !errors.Is(hostErr, ErrChannelBinding) || !errors.Is(clientErr, ErrChannelBinding) {
				t.Fatalf("mismatched context accepted: %v / %v", hostErr, clientErr)
			}
		})
	}
}
