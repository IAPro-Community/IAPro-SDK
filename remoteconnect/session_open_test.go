// SPDX-License-Identifier: MIT

package remoteconnect

import (
	"context"
	"encoding/json"
	"testing"
)

func TestValidateEndpointURL(t *testing.T) {
	if err := ValidateEndpointURL("https://abc-123.trycloudflare.com"); err != nil {
		t.Fatalf("expected quick tunnel accepted, got %v", err)
	}
	if err := ValidateEndpointURL("https://node.example.org", "https://node.example.org"); err != nil {
		t.Fatalf("expected allowlisted origin accepted, got %v", err)
	}
	for _, bad := range []string{
		"http://node.example.org",
		"https://evil.example.org",
		"https://node.example.org/path",
		"https://node.example.org?token=1",
		"https://user:pass@node.example.org",
	} {
		if err := ValidateEndpointURL(bad, "https://node.example.org"); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestNewSessionOpenOperation(t *testing.T) {
	op, err := NewSessionOpenOperation([]string{"full", "read"}, func(_ context.Context, g DeviceGrant, route string) (SessionOpenResponse, error) {
		return SessionOpenResponse{URL: "https://node.example.org/#boot=" + g.DeviceID, Machine: "workstation"}, nil
	})
	if err != nil {
		t.Fatalf("NewSessionOpenOperation: %v", err)
	}
	raw, err := op.Handle(context.Background(), DeviceGrant{DeviceID: "dev1", Scope: "read"}, json.RawMessage(`{"route":"/today"}`))
	if err != nil {
		t.Fatalf("expected allowed scope to succeed: %v", err)
	}
	var resp SessionOpenResponse
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Machine != "workstation" {
		t.Fatalf("unexpected resp: %s (%v)", string(raw), err)
	}
	// Unknown scope must fail closed.
	if _, err := op.Handle(context.Background(), DeviceGrant{DeviceID: "dev1", Scope: "admin"}, json.RawMessage(`null`)); err == nil {
		t.Fatal("expected unknown scope denied")
	}
	// Revoked grant must fail closed.
	if _, err := op.Handle(context.Background(), DeviceGrant{DeviceID: "dev1", Scope: "read", RevokedAt: 1}, json.RawMessage(`null`)); err == nil {
		t.Fatal("expected revoked grant denied")
	}
	// Unknown field in payload must fail closed.
	if _, err := op.Handle(context.Background(), DeviceGrant{DeviceID: "dev1", Scope: "read"}, json.RawMessage(`{"url":"https://evil"}`)); err == nil {
		t.Fatal("expected unknown field rejected")
	}
}
