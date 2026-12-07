package remoteconnect

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"
)

func TestOperationEnvelopeStrict(t *testing.T) {
	valid := `{"version":1,"id":1,"operation":"workspace.read","payload":null}`
	if _, err := decodeOperationRequest([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`{"version":1,"id":1,"id":2,"operation":"workspace.read","payload":null}`,
		`{"version":1,"id":1,"operation":"/api/admin","payload":null}`,
		`{"version":1,"id":1,"operation":"workspace.read","payload":null,"scope":"full"}`,
		`{"version":2,"id":1,"operation":"workspace.read","payload":null}`,
		`{"version":1,"id":0,"operation":"workspace.read","payload":null}`,
		valid + "{}",
	} {
		if _, err := decodeOperationRequest([]byte(s)); err == nil {
			t.Fatalf("accepted malformed envelope: %s", s)
		}
	}
	if _, err := decodeOperationResponse([]byte(`{"version":1,"id":2,"status":"ok","payload":null}`), 1); err == nil {
		t.Fatal("accepted mismatched response ID")
	}
	if _, err := decodeOperationResponse([]byte(`{"version":1,"id":1,"status":"denied","payload":42}`), 1); err == nil {
		t.Fatal("accepted payload on denied response")
	}
}

func TestOperationFrameRejectsOversizeBeforeBody(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		var header [4]byte
		binary.BigEndian.PutUint32(header[:], MaxOperationFrame+1)
		_, _ = a.Write(header[:])
	}()
	if _, err := readOperationFrame(b); !errors.Is(err, ErrOperationProtocol) {
		t.Fatal("oversize not rejected")
	}
}

func TestOperationClientFailsClosedOnAmbiguousResponse(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c, err := NewOperationClient(a)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = readOperationFrame(b)
		_ = writeOperationFrame(b, []byte(`{"version":1,"id":9,"status":"ok","payload":null}`))
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.Call(ctx, "fixture.read", json.RawMessage("null")); !errors.Is(err, ErrOperationUncertain) {
		t.Fatalf("wrong outcome: %v", err)
	}
	if _, err := c.Call(ctx, "fixture.read", json.RawMessage("null")); !errors.Is(err, ErrOperationProtocol) {
		t.Fatal("ambiguous channel reused")
	}
}

func TestOperationRouterRejectsInvalidRegistration(t *testing.T) {
	handle := func(context.Context, DeviceGrant, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage("null"), nil
	}
	for _, entries := range [][]Operation{
		nil,
		{{Name: "fixture.read", Scopes: []string{"*"}, Handle: handle}},
		{{Name: "fixture.read", Scopes: []string{"read", "read"}, Handle: handle}},
		{{Name: "fixture.read", Scopes: []string{"read"}}},
		{{Name: "fixture.read", Scopes: []string{"read"}, Handle: handle}, {Name: "fixture.read", Scopes: []string{"full"}, Handle: handle}},
	} {
		if _, err := NewOperationRouter(entries); err == nil {
			t.Fatal("accepted invalid registration")
		}
	}
}

func TestOperationClientRejectsOversizeBeforeWire(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c, err := NewOperationClient(a)
	if err != nil {
		t.Fatal(err)
	}
	payload := append([]byte{'"'}, bytes.Repeat([]byte{'x'}, MaxOperationFrame)...)
	payload = append(payload, '"')
	if _, err := c.Call(context.Background(), "fixture.read", payload); !errors.Is(err, ErrOperationProtocol) {
		t.Fatal("oversized request accepted")
	}
}
