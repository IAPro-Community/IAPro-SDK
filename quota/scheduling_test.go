// SPDX-License-Identifier: MIT
package quota

import (
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers/spec"
)

func geminiView(now time.Time, remaining float64, resetIn *time.Duration) *QuotaView {
	w := model.UsageWindow{Group: "gemini", Kind: "5h", RemainingPercent: &remaining}
	if resetIn != nil {
		reset := now.Add(*resetIn)
		w.ResetTime = &reset
	}
	qv := BuildQuotaView(model.UsageSnapshot{
		ProviderID: "agy",
		ProfileID:  "p",
		Status:     model.UsageLive,
		FetchedAt:  now,
		Windows:    []model.UsageWindow{w},
	}, "p@example.com", "")
	return &qv
}

func dur(d time.Duration) *time.Duration { return &d }

func TestReplenishUrgencyNeverInventsResetTime(t *testing.T) {
	now := time.Now()
	if got := geminiView(now, 40, nil).ReplenishUrgencyForTierAt(spec.GroupTierPrimary, now); got != 0 {
		t.Fatalf("urgency without reset time = %v, want 0", got)
	}
	if got := geminiView(now, 40, dur(10*24*time.Hour)).ReplenishUrgencyForTierAt(spec.GroupTierPrimary, now); got != 0 {
		t.Fatalf("urgency beyond horizon = %v, want 0", got)
	}
	if got := geminiView(now, 0, dur(time.Minute)).ReplenishUrgencyForTierAt(spec.GroupTierPrimary, now); got != 0 {
		t.Fatalf("urgency for exhausted group = %v, want 0", got)
	}
}

func TestReplenishUrgencyGrowsAsResetApproaches(t *testing.T) {
	now := time.Now()
	soon := geminiView(now, 40, dur(20*time.Minute)).ReplenishUrgencyForTierAt(spec.GroupTierPrimary, now)
	far := geminiView(now, 40, dur(6*24*time.Hour)).ReplenishUrgencyForTierAt(spec.GroupTierPrimary, now)
	if !(soon > far && soon > 0.9 && far > 0 && far < 0.2) {
		t.Fatalf("urgency soon=%v far=%v, want soon>0.9 and 0<far<0.2", soon, far)
	}
}

func TestSchedulingPointsSpendExpiringQuotaFirst(t *testing.T) {
	now := time.Now()
	expiring, _, ok1 := geminiView(now, 40, dur(20*time.Minute)).SchedulingPointsAt(now)
	fuller, _, ok2 := geminiView(now, 60, dur(6*24*time.Hour)).SchedulingPointsAt(now)
	if !ok1 || !ok2 || expiring <= fuller {
		t.Fatalf("expiring 40%% (%v) should outrank fuller 60%% resetting in days (%v)", expiring, fuller)
	}
}

func TestSchedulingPointsAlmostEmptyNeverWinsOnUrgency(t *testing.T) {
	now := time.Now()
	nearEmpty, _, _ := geminiView(now, 4, dur(time.Minute)).SchedulingPointsAt(now)
	healthy, _, _ := geminiView(now, 60, dur(6*24*time.Hour)).SchedulingPointsAt(now)
	if nearEmpty >= healthy {
		t.Fatalf("near-empty account (%v) must not beat a healthy one (%v)", nearEmpty, healthy)
	}
}

func TestSchedulingPointsWithoutResetMatchRemaining(t *testing.T) {
	now := time.Now()
	points, tier, ok := geminiView(now, 55, nil).SchedulingPointsAt(now)
	if !ok || tier != spec.GroupTierPrimary || points != 55 {
		t.Fatalf("points=%v tier=%v ok=%v, want 55/primary/true", points, tier, ok)
	}
	if _, _, ok := (&QuotaView{}).SchedulingPointsAt(now); ok {
		t.Fatal("view without groups must not report scheduling points")
	}
	if points, _, ok := geminiView(now, 0, nil).SchedulingPointsAt(now); !ok || points != 0 {
		t.Fatalf("exhausted group points=%v ok=%v, want 0/true", points, ok)
	}
}
