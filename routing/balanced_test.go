// SPDX-License-Identifier: MIT
package routing

import (
	"math"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers/spec"
	"github.com/IAPro-Community/IAPro-SDK/quota"
)

func agySnapshot(profile string, gemini5h, geminiWeek, claude5h, claudeWeek float64, fetchedAt time.Time) model.UsageSnapshot {
	return model.UsageSnapshot{
		ProviderID: "agy",
		ProfileID:  profile,
		Status:     model.UsageLive,
		Source:     model.SourceCLIOutput,
		FetchedAt:  fetchedAt,
		Windows: []model.UsageWindow{
			{Group: "gemini", Kind: "5h", RemainingPercent: &gemini5h},
			{Group: "gemini", Kind: "weekly", RemainingPercent: &geminiWeek},
			{Group: "claude_gpt", Kind: "claude_5h", RemainingPercent: &claude5h},
			{Group: "claude_gpt", Kind: "claude_weekly", RemainingPercent: &claudeWeek},
		},
	}
}

func TestRankAndSelectAGYPrimaryBeatsAuxiliary100(t *testing.T) {
	now := time.Now()
	candidates := []SelectionCandidate{
		{
			Scope:         model.AccountScope{ProviderID: "agy", ProfileID: "low-gemini-high-claude", AccountID: "a1", IdentityVersion: "1"},
			ProviderID:    "agy",
			ProfileID:     "low-gemini-high-claude",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("low-gemini-high-claude", 5, 80, 100, 100, now),
		},
		{
			Scope:         model.AccountScope{ProviderID: "agy", ProfileID: "high-gemini-zero-claude", AccountID: "a2", IdentityVersion: "1"},
			ProviderID:    "agy",
			ProfileID:     "high-gemini-zero-claude",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("high-gemini-zero-claude", 90, 95, 0, 0, now),
		},
	}

	decision := RankAndSelect(SelectionRequest{
		ProviderID: "agy",
		Balanced:   true,
		Now:        now,
	}, candidates)

	if decision.Selected == nil || decision.Selected.ProfileID != "high-gemini-zero-claude" {
		t.Fatalf("expected high-gemini-zero-claude to win, got %+v (%s)", decision.Selected, decision.Explanation)
	}
	if decision.UsedAuxiliaryFallback {
		t.Fatalf("must not mark UsedAuxiliaryFallback when primary quota is available")
	}
	if decision.ActiveTier != spec.GroupTierPrimary {
		t.Fatalf("expected primary tier, got %s", decision.ActiveTier)
	}
}

func TestRankAndSelectAGYFallsBackToAuxiliaryOnlyWhenAllPrimaryExhausted(t *testing.T) {
	now := time.Now()
	candidates := []SelectionCandidate{
		{
			Scope:         model.AccountScope{ProviderID: "agy", ProfileID: "zero-gemini-mid-claude", AccountID: "a1", IdentityVersion: "1"},
			ProviderID:    "agy",
			ProfileID:     "zero-gemini-mid-claude",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("zero-gemini-mid-claude", 0, 80, 40, 100, now),
		},
		{
			Scope:         model.AccountScope{ProviderID: "agy", ProfileID: "zero-gemini-full-claude", AccountID: "a2", IdentityVersion: "1"},
			ProviderID:    "agy",
			ProfileID:     "zero-gemini-full-claude",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("zero-gemini-full-claude", 0, 90, 100, 100, now),
		},
	}

	decision := RankAndSelect(SelectionRequest{
		ProviderID: "agy",
		Balanced:   true,
		Now:        now,
	}, candidates)

	if decision.Selected == nil || decision.Selected.ProfileID != "zero-gemini-full-claude" {
		t.Fatalf("expected zero-gemini-full-claude via auxiliary fallback, got %+v", decision.Selected)
	}
	if !decision.UsedAuxiliaryFallback || decision.ActiveTier != spec.GroupTierAuxiliary {
		t.Fatalf("expected auxiliary fallback flag and tier, got aux=%t tier=%s", decision.UsedAuxiliaryFallback, decision.ActiveTier)
	}
}

func TestRankAndSelectExplicitAuxiliaryModelTargetsClaudePool(t *testing.T) {
	now := time.Now()
	candidates := []SelectionCandidate{
		{
			ProviderID:    "agy",
			ProfileID:     "acc1",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("acc1", 100, 100, 10, 100, now),
		},
		{
			ProviderID:    "agy",
			ProfileID:     "acc2",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("acc2", 0, 0, 85, 90, now),
		},
	}

	decision := RankAndSelect(SelectionRequest{
		ProviderID:  "agy",
		TargetModel: "claude-sonnet-4",
		Balanced:    true,
		Now:         now,
	}, candidates)

	if decision.Selected == nil || decision.Selected.ProfileID != "acc2" {
		t.Fatalf("explicit claude model should select acc2 with 85%% claude pool, got %+v", decision.Selected)
	}
}

func TestRankAndSelectFlagsStaleAccountsForRefreshEvenWhenAnotherAccountIsFresh(t *testing.T) {
	now := time.Now()
	staleAt := now.Add(-20 * time.Minute)
	candidates := []SelectionCandidate{
		{
			Scope:         model.AccountScope{ProviderID: "agy", ProfileID: "fresh-low", AccountID: "a1", IdentityVersion: "1"},
			ProviderID:    "agy",
			ProfileID:     "fresh-low",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("fresh-low", 20, 80, 100, 100, now),
		},
		{
			Scope:         model.AccountScope{ProviderID: "agy", ProfileID: "stale-high", AccountID: "a2", IdentityVersion: "1"},
			ProviderID:    "agy",
			ProfileID:     "stale-high",
			Authenticated: true,
			Health:        "healthy",
			Snapshot:      agySnapshot("stale-high", 100, 100, 100, 100, staleAt),
		},
	}

	decision := RankAndSelect(SelectionRequest{
		ProviderID: "agy",
		Balanced:   true,
		Now:        now,
	}, candidates)

	if len(decision.NeedsRefresh) != 1 || decision.NeedsRefresh[0].ProfileID != "stale-high" {
		t.Fatalf("expected stale-high in NeedsRefresh even though fresh-low is eligible, got %+v", decision.NeedsRefresh)
	}
	if decision.Selected == nil || decision.Selected.ProfileID != "fresh-low" {
		t.Fatalf("expected fresh-low as interim eligible before refresh, got %+v", decision.Selected)
	}
}

func TestRankAndSelectBalancedRotatesOnlyAmongTopTies(t *testing.T) {
	now := time.Now()
	candidates := []SelectionCandidate{
		{ProviderID: "codex", ProfileID: "a", Authenticated: true, Health: "healthy", Snapshot: agySnapshot("a", 90, 90, 0, 0, now)},
		{ProviderID: "codex", ProfileID: "b", Authenticated: true, Health: "healthy", Snapshot: agySnapshot("b", 90, 90, 0, 0, now)},
		{ProviderID: "codex", ProfileID: "c", Authenticated: true, Health: "healthy", Snapshot: agySnapshot("c", 50, 90, 0, 0, now)},
	}
	for i := range candidates {
		candidates[i].Snapshot.ProviderID = "codex"
		candidates[i].Snapshot.Windows = candidates[i].Snapshot.Windows[:2]
		candidates[i].Snapshot.Windows[0].Group = ""
		candidates[i].Snapshot.Windows[1].Group = ""
	}

	d1 := RankAndSelect(SelectionRequest{ProviderID: "codex", Balanced: true, LastSelectedID: "a", Now: now}, candidates)
	if d1.Selected == nil || d1.Selected.ProfileID != "b" {
		t.Fatalf("expected rotation to b after a, got %+v", d1.Selected)
	}
	d2 := RankAndSelect(SelectionRequest{ProviderID: "codex", Balanced: true, LastSelectedID: "b", Now: now}, candidates)
	if d2.Selected == nil || d2.Selected.ProfileID != "a" {
		t.Fatalf("expected rotation back to a (never c at 50%%), got %+v", d2.Selected)
	}
	_ = quota.ReasonOK
}

func TestRankAndSelectDoesNotGuessUnknownModelGroup(t *testing.T) {
	decision := RankAndSelect(SelectionRequest{ProviderID: "codex", TargetModel: "unmapped-model", Now: time.Now()}, nil)
	if decision.Selected != nil || decision.ReasonCode != "UNKNOWN_MODEL_GROUP" {
		t.Fatal("unknown model must not select an unrelated pool")
	}
}

func codexLikeCandidate(profile string, remaining float64, resetIn *time.Duration, now time.Time) SelectionCandidate {
	w := model.UsageWindow{Group: "gemini", Kind: "5h", RemainingPercent: &remaining}
	if resetIn != nil {
		reset := now.Add(*resetIn)
		w.ResetTime = &reset
	}
	return SelectionCandidate{
		Scope:         model.AccountScope{ProviderID: "agy", ProfileID: profile, AccountID: profile, IdentityVersion: "1"},
		ProviderID:    "agy",
		ProfileID:     profile,
		Authenticated: true,
		Health:        "healthy",
		Snapshot: model.UsageSnapshot{
			ProviderID: "agy", ProfileID: profile, Status: model.UsageLive,
			Source: model.SourceCLIOutput, FetchedAt: now, Windows: []model.UsageWindow{w},
		},
	}
}

func TestRankAndSelectSpendsQuotaAboutToResetFirst(t *testing.T) {
	now := time.Now()
	soon, far := 20*time.Minute, 6*24*time.Hour
	for _, balanced := range []bool{false, true} {
		candidates := []SelectionCandidate{
			codexLikeCandidate("fuller-resets-late", 60, &far, now),
			codexLikeCandidate("expiring-soon", 40, &soon, now),
		}
		decision := RankAndSelect(SelectionRequest{ProviderID: "agy", Balanced: balanced, Now: now}, candidates)
		if decision.Selected == nil || decision.Selected.ProfileID != "expiring-soon" {
			t.Fatalf("balanced=%v: expected expiring-soon, got %+v (%s)", balanced, decision.Selected, decision.Explanation)
		}
	}
}

func TestRankAndSelectWithoutResetTimesKeepsHighestRemaining(t *testing.T) {
	now := time.Now()
	candidates := []SelectionCandidate{
		codexLikeCandidate("low", 40, nil, now),
		codexLikeCandidate("high", 60, nil, now),
	}
	decision := RankAndSelect(SelectionRequest{ProviderID: "agy", Balanced: true, Now: now}, candidates)
	if decision.Selected == nil || decision.Selected.ProfileID != "high" {
		t.Fatalf("expected high, got %+v (%s)", decision.Selected, decision.Explanation)
	}
}

func TestRankWithScorePreservesTierAndEligibility(t *testing.T) {
	now := time.Now()
	req := SelectionRequest{ProviderID: "agy", Now: now}
	live := func(name string, primary float64) SelectionCandidate {
		return SelectionCandidate{ProviderID: "agy", ProfileID: name, Authenticated: true, Snapshot: agySnapshot(name, primary, primary, 100, 100, now)}
	}
	candidates := []SelectionCandidate{live("disabled", 100), live("aux", 0), live("roomy", 90), live("preferred", 30)}
	candidates[0].Disabled = true
	if got := RankAndSelect(req, candidates); got.Selected == nil || got.Selected.ProfileID != "roomy" {
		t.Fatal("default policy changed")
	}
	count := 0
	got := RankWithScore(req, candidates, func(index int, remaining, points float64) float64 {
		count++
		if index < 2 || remaining != points {
			t.Fatalf("unexpected score input %d %.2f %.2f", index, remaining, points)
		}
		if index == 3 {
			return points + 1000
		}
		return points
	})
	if count != 2 || got.Selected == nil || got.Selected.ProfileID != "preferred" || got.Evaluations[3].Score != 1030 || got.Evaluations[0].Eligible {
		t.Fatalf("unexpected decision: %+v", got)
	}
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		got := RankWithScore(req, candidates, func(int, float64, float64) float64 { return value })
		if got.Selected != nil || got.ReasonCode != "INVALID_HOST_SCORE" {
			t.Fatal("invalid score accepted")
		}
	}
	req.Balanced = true
	got = RankWithScore(req, candidates, func(int, float64, float64) float64 { t.Fatal("host score changed balanced policy"); return 0 })
	if got.Selected == nil || got.Selected.ProfileID != "roomy" {
		t.Fatal("balanced winner changed")
	}
}
