package codex

import (
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

func TestParseUsageDoesNotFabricateWindowKindOrLiveWithoutPercent(t *testing.T) {
	scope := model.AccountScope{ProviderID: "codex", ProfileID: "p1", AccountID: "acct-1", IdentityVersion: "v1"}
	raw := []byte(`{
		"accountId": "acct-1",
		"rateLimits": {
			"primary": { "usedPercent": 25 },
			"secondary": { "windowDurationMins": 10080, "usedPercent": 10 }
		}
	}`)
	snap, err := ParseUsage(raw, scope, "acct-1", time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.Windows) != 2 {
		t.Fatalf("expected 2 windows, got %d", len(snap.Windows))
	}
	if snap.Windows[0].Kind != "unknown" {
		t.Fatalf("expected missing windowDurationMins to map to \"unknown\", got %q", snap.Windows[0].Kind)
	}
	if snap.Windows[1].Kind != "weekly" {
		t.Fatalf("expected 10080 mins to map to \"weekly\", got %q", snap.Windows[1].Kind)
	}

	unmeasured := []byte(`{
		"accountId": "acct-1",
		"rateLimits": {
			"primary": { "windowDurationMins": 300 }
		}
	}`)
	snap2, err := ParseUsage(unmeasured, scope, "acct-1", time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snap2.Status != model.UsageUnknown {
		t.Fatalf("expected unmeasured window to downgrade UsageLive to UsageUnknown, got %q", snap2.Status)
	}
}
