package remoteconnect

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestAwaitResumeAdmissionRequiresAcknowledgement(t *testing.T) {
	for _, name := range []string{"admitted", "wrong_ack", "closed"} {
		t.Run(name, func(t *testing.T) {
			hostPub, hostKey := tlsFixtureKey(t)
			devicePub, deviceKey := tlsFixtureKey(t)
			host, client := peerTLSPair(t, hostKey, deviceKey, hostPub, devicePub)
			if host.err != nil || client.err != nil {
				t.Fatalf("TLS setup failed: %v / %v", host.err, client.err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				switch name {
				case "admitted":
					_, err := io.WriteString(host.conn, resumeAdmissionAck)
					done <- err
				case "wrong_ack":
					_, err := io.WriteString(host.conn, "wrong.remoteconnect.admitted.v1\n")
					done <- err
				default:
					done <- host.conn.NetConn().Close()
				}
			}()
			err := AwaitResumeAdmission(ctx, client.conn)
			if name == "admitted" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrRemoteAdmission) {
				t.Fatal("unexpected admission")
			}
			<-done
		})
	}
}
