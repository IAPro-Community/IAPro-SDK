package codex

import (
	"context"
	"errors"
	"testing"
)

func TestExternalAccountIDIsAttributionOnly(t *testing.T) {
	raw := []byte(`{"tokens":{"account_id":"synthetic","access_token":"never-return-this"}}`)
	id, err := ExternalAccountID(raw)
	if err != nil || id != "synthetic" {
		t.Fatalf("unexpected account attribution: %q %v", id, err)
	}
	if _, err := ExternalAccountID([]byte(`{"tokens":{"access_token":"secret"}}`)); err == nil {
		t.Fatal("missing identity accepted")
	}
}

func TestDefaultLoginStatusRequiresRecognizedOutputAndSuccessfulExit(t *testing.T) {
	for _, attempt := range []struct {
		name          string
		mode          string
		authenticated bool
		wantErr       error
	}{
		{"signed in", "login-in", true, nil},
		{"signed out", "login-out", false, nil},
		{"unknown successful output", "login-unknown", false, ErrProcess},
		{"failed process claiming login", "login-failed", false, ErrProcess},
	} {
		t.Run(attempt.name, func(t *testing.T) {
			ok, err := CheckLoginStatus(context.Background(), fixtureLaunch(attempt.mode))
			if ok != attempt.authenticated || !errors.Is(err, attempt.wantErr) {
				t.Fatalf("status = %v, %v; want %v, %v", ok, err, attempt.authenticated, attempt.wantErr)
			}
		})
	}
	if _, err := CheckLoginStatus(context.Background(), nil); !errors.Is(err, ErrLaunch) {
		t.Fatalf("missing launch = %v", err)
	}
}
