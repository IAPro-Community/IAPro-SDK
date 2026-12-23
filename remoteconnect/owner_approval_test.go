package remoteconnect

import (
	"context"
	"testing"
	"time"
)

func TestOwnerApprovalQueueBindsDecisionAndCancellation(t *testing.T) {
	q := NewOwnerApprovalQueue()
	id, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	device, err := NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	approval := PairingApproval{OfferID: id, DeviceID: device, Scope: "viewer", ComparisonCode: "123456", ExpiresAt: time.Now().Add(time.Minute).Unix()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan bool, 1)
	go func() {
		label, ok := q.Request(ctx, approval)
		result <- ok && label == "Phone"
	}()
	for len(q.Pending()) == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if len(q.Pending()) != 1 {
		t.Fatal("no pending local approval")
	}
	if q.Decide(id, device, "controller", "123456", "Phone", true) == nil ||
		q.Decide(id, device, "viewer", "654321", "Phone", true) == nil ||
		q.Decide(id, device, "viewer", "123456", "", true) == nil {
		t.Fatal("incorrect scope, code or label accepted")
	}
	if err := q.Decide(id, device, "viewer", "123456", "Phone", true); err != nil {
		t.Fatal(err)
	}
	if !<-result || len(q.Pending()) != 0 || q.Decide(id, device, "viewer", "123456", "Phone", true) == nil {
		t.Fatal("decision was not consumed exactly once")
	}
	run, stop := context.WithCancel(ctx)
	go func() {
		_, ok := q.Request(run, approval)
		result <- ok
	}()
	for len(q.Pending()) == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	stop()
	if <-result || len(q.Pending()) != 0 || q.Decide(id, device, "viewer", "123456", "Phone", true) == nil {
		t.Fatal("canceled approval remained usable")
	}
}
