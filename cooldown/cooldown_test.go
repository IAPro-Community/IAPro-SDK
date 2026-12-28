// SPDX-License-Identifier: MIT

package cooldown

import (
	"context"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

func TestDecidePrecedenceNeverShortensAuthoritativeCooldown(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	scope := model.AccountScope{ProviderID: "codex", ProfileID: "p1", AccountID: "a1", IdentityVersion: "v1"}
	reset := now.Add(2 * time.Hour)

	first, changed := Decide(nil, FailureSignal{
		Scope:   scope,
		Reason:  model.FailureRateLimit,
		ResetAt: &reset,
	}, now)
	if !changed || first.Source != SourceResetAt || !first.Until.Equal(reset) {
		t.Fatalf("unexpected initial entry: (%+v, %v)", first, changed)
	}

	// Shorter heuristic must NOT shorten ResetAt.
	kept, changed := Decide(&first, FailureSignal{
		Scope:             scope,
		Reason:            model.FailureRateLimit,
		HeuristicDuration: 5 * time.Minute,
	}, now.Add(time.Minute))
	if changed || kept.Source != SourceResetAt || !kept.Until.Equal(reset) {
		t.Fatalf("heuristic shortened authoritative cooldown: (%+v, %v)", kept, changed)
	}

	// Shorter RetryAfter must NOT shorten ResetAt.
	short := 10 * time.Minute
	kept2, changed := Decide(&first, FailureSignal{
		Scope:      scope,
		Reason:     model.FailureRateLimit,
		RetryAfter: &short,
	}, now.Add(time.Minute))
	if changed || kept2.Source != SourceResetAt || !kept2.Until.Equal(reset) {
		t.Fatalf("retry-after shortened ResetAt cooldown: (%+v, %v)", kept2, changed)
	}

	// Explicit newer ResetAt replaces ResetAt even if earlier.
	earlierReset := now.Add(45 * time.Minute)
	updated, changed := Decide(&first, FailureSignal{
		Scope:   scope,
		Reason:  model.FailureRateLimit,
		ResetAt: &earlierReset,
	}, now.Add(time.Minute))
	if !changed || updated.Source != SourceResetAt || !updated.Until.Equal(earlierReset) {
		t.Fatalf("expected authoritative ResetAt update, got (%+v, %v)", updated, changed)
	}

	// Expired cooldown is replaced freely.
	expired := first
	expired.Until = now.Add(-time.Second)
	if IsActive(expired, now) {
		t.Fatal("expired entry reported active")
	}
	fresh, changed := Decide(&expired, FailureSignal{Scope: scope, Reason: model.FailureRateLimit}, now)
	if !changed || fresh.Source != SourceHeuristic || !fresh.Until.Equal(now.Add(DefaultHeuristicDuration)) {
		t.Fatalf("expected fresh heuristic after expiry, got (%+v, %v)", fresh, changed)
	}
}

func TestMemoryStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	e := Entry{Source: SourceHeuristic, Until: time.Now().Add(time.Minute)}
	if err := st.Put(ctx, "k", e); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.Get(ctx, "k")
	if err != nil || !ok || got.Source != SourceHeuristic {
		t.Fatalf("unexpected Get: (%+v, %v, %v)", got, ok, err)
	}
	if err := st.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.Get(ctx, "k"); ok {
		t.Fatal("expected deleted entry to be absent")
	}
}

func TestEffectiveDeadlineExpiredResetAtDoesNotFallBackToHeuristic(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	past := now.Add(-5 * time.Minute)
	retryHint := 10 * time.Minute
	retry, reset, src, hasSignal := EffectiveDeadline(FailureSignal{
		ResetAt:    &past,
		RetryAfter: &retryHint,
	}, now)
	if !hasSignal || src != SourceResetAt || retry != 0 || !reset.Equal(past) {
		t.Fatalf("expired ResetAt must win without inventing cooldown: (%v, %v, %s, %v)", retry, reset, src, hasSignal)
	}
}
