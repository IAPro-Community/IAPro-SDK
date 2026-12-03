package remoteconnect

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPairingLauncherURL(t *testing.T) {
	f := newGateFixture(t)
	offer, err := f.gate.IssuePairingOffer("read")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	link, err := offer.LauncherURL(now)
	if err != nil {
		t.Fatal(err)
	}
	prefix := offer.Audience + "/#rc1="
	if !strings.HasPrefix(link, prefix) || strings.Contains(link, "?") || len(link) > MaxPairingURLBytes {
		t.Fatal("invalid launcher URL")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(link, prefix))
	if err != nil {
		t.Fatal(err)
	}
	var payload []json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload) != 11 {
		t.Fatal("invalid compact offer")
	}
	var secret string
	if err := json.Unmarshal(payload[2], &secret); err != nil || secret != offer.Secret {
		t.Fatal("wrong secret")
	}
	if _, err := offer.LauncherURL(time.Unix(offer.ExpiresAt, 0)); err == nil {
		t.Fatal("expired offer exported")
	}
	offer.Endpoint.Sequence++
	if _, err := offer.LauncherURL(now); err == nil {
		t.Fatal("tampered endpoint exported")
	}
}
