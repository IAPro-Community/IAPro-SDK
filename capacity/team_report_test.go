package capacitymonitor

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

func TestProjectTeamCapacity(t *testing.T) {
	now := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	remaining := 12.0
	scope := model.AccountScope{ProviderID: "codex", ProfileID: "private-profile", AccountID: "private-account", IdentityVersion: "private-version", CredentialScope: "private-path"}
	binding := TeamBinding{AssignmentID: "12345678-1234-1234-1234-123456789abc", Scope: scope}
	snap := model.UsageSnapshot{ProviderID: "codex", ProfileID: scope.ProfileID, AccountScope: scope,
		FetchedAt: now, Status: model.UsageLive, Account: "private-email", Error: "private-error",
		Windows: []model.UsageWindow{{Kind: "5h", Group: "primary", RemainingPercent: &remaining, ResetTime: &reset, ResetDescription: "private-description"}}}
	report, err := ProjectTeamCapacity(binding, snap, now, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Windows) != 1 || report.Windows[0].State != StateWarning || !report.Windows[0].ExpiresAt.Equal(reset) || report.Windows[0].ResetAt == nil {
		t.Fatalf("unexpected report: %+v", report)
	}
	data, err := json.Marshal(report)
	if err != nil || strings.Contains(string(data), "private-") {
		t.Fatalf("private data or marshal error: %s, %v", data, err)
	}
	stale, err := ProjectTeamCapacity(binding, snap, reset, 2*time.Hour)
	if err != nil || stale.Windows[0].State != StateUnknown || stale.Windows[0].RemainingPercent != nil {
		t.Fatalf("expired reset cannot imply capacity: %+v, %v", stale, err)
	}
	snap.AccountScope.IdentityVersion = "changed"
	if _, err := ProjectTeamCapacity(binding, snap, now, time.Hour); err == nil {
		t.Fatal("account change must reject export")
	}
	snap.AccountScope = scope
	snap.FetchedAt = time.Time{}
	snap.Status = model.UsageRateLimited
	if _, err := ProjectTeamCapacity(binding, snap, now, time.Hour); err == nil {
		t.Fatal("missing observation time must reject export")
	}
}
