package routing

import (
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/quota"
)

func TestSelectFallbackEnforcesRequestedModelLock(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	source := model.AccountScope{ProviderID: "codex", ProfileID: "p1", AccountID: "a1", IdentityVersion: "v1"}
	target := model.AccountScope{ProviderID: "codex", ProfileID: "p2", AccountID: "a2", IdentityVersion: "v1"}
	expiry := now.Add(time.Minute)
	req := SwitchRequest{
		OwnerID:        "owner-1",
		RunID:          "run-1",
		Source:         source,
		RequestedModel: "gpt-5-codex",
		AllowSwitch:    true,
		BeforeDispatch: true,
		Now:            now,
	}
	wrongModel := Account{
		OwnerID:         "owner-1",
		Scope:           target,
		QuotaScope:      target,
		Model:           "gpt-4o-mini",
		Authorized:      true,
		TermsPermit:     true,
		ModelCompatible: true, // even if host marks compatible, RequestedModel must lock!
		GroupMapped:     true,
		ExpiresAt:       expiry,
		Eligibility: quota.EligibilityInput{
			Authenticated: true,
			Health:        "healthy",
			View: quota.QuotaView{
				Provider:    "codex",
				Profile:     "p2",
				Scope:       target,
				ExpiresAt:   &expiry,
				Status:      "LIVE",
				FetchedAt:   now,
				Available:   true,
				ModelGroups: []quota.ModelGroup{{Windows: []quota.Window{{Kind: "5h", Remaining: 80, Status: "LIVE"}}}},
			},
		},
	}
	if _, err := SelectFallback(req, []Account{wrongModel}); err == nil {
		t.Fatal("expected SelectFallback to reject mismatched model when RequestedModel is set")
	}

	matching := wrongModel
	matching.Model = "gpt-5-codex"
	got, err := SelectFallback(req, []Account{wrongModel, matching})
	if err != nil {
		t.Fatalf("expected matching model candidate to succeed, got %v", err)
	}
	if got.Model != "gpt-5-codex" {
		t.Fatalf("got model %q, want gpt-5-codex", got.Model)
	}
}
