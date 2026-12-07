// SPDX-License-Identifier: MIT
package quota

import (
	"time"

	"github.com/IAPro-Community/IAPro-SDK/providers/spec"
)

// ReplenishHorizon is the window in which an approaching quota reset starts to
// matter for scheduling. A reset further away than the horizon adds no urgency.
const ReplenishHorizon = 7 * 24 * time.Hour

// ReplenishUrgencyAt returns 0..1 for how soon the capacity that currently
// limits this group is replenished. The limiting (lowest remaining) window
// decides: spending quota that is about to reset costs nothing, spending quota
// that resets in days is a real loss.
//
// It never invents data: a group without a future reset time, without measured
// remaining capacity, or with only unknown windows has urgency 0.
func (g ModelGroup) ReplenishUrgencyAt(now time.Time) float64 {
	var limiting *Window
	for i := range g.Windows {
		w := &g.Windows[i]
		if w.Kind == "unknown" || windowExpired(*w, now) {
			continue
		}
		switch {
		case limiting == nil, w.Remaining < limiting.Remaining:
			limiting = w
		case w.Remaining == limiting.Remaining && limiting.ResetTime == nil && w.ResetTime != nil:
			limiting = w
		}
	}
	if limiting == nil || limiting.ResetTime == nil || limiting.Remaining <= 0 {
		return 0
	}
	until := limiting.ResetTime.Sub(now)
	if until <= 0 {
		return 0
	}
	return clampUnit(1 - float64(until)/float64(ReplenishHorizon))
}

// bestGroupInTierAt returns the usable group with the most remaining capacity
// in the tier, matching tierRemainingAt.
func (qv *QuotaView) bestGroupInTierAt(tier spec.GroupTier, now time.Time) (ModelGroup, float64, bool) {
	if qv == nil {
		return ModelGroup{}, 0, false
	}
	var best ModelGroup
	bestRem := 0.0
	found := false
	for _, g := range qv.ModelGroups {
		if g.EffectiveTier() != tier {
			continue
		}
		rem, ok := g.GroupRemainingAt(now)
		if !ok {
			continue
		}
		if !found || rem > bestRem {
			best, bestRem, found = g, rem, true
		}
	}
	return best, bestRem, found
}

// ReplenishUrgencyForTierAt is the urgency of the best usable group in a tier.
func (qv *QuotaView) ReplenishUrgencyForTierAt(tier spec.GroupTier, now time.Time) float64 {
	g, _, ok := qv.bestGroupInTierAt(tier, now)
	if !ok {
		return 0
	}
	return g.ReplenishUrgencyAt(now)
}

// ReplenishUrgencyForKeyAt is the urgency of one group addressed by its key.
func (qv *QuotaView) ReplenishUrgencyForKeyAt(groupKey string, now time.Time) float64 {
	if qv == nil {
		return 0
	}
	for _, g := range qv.ModelGroups {
		if g.Key == groupKey {
			return g.ReplenishUrgencyAt(now)
		}
	}
	return 0
}

// SchedulingPointsAt ranks an account within the first tier that still has
// capacity (primary before auxiliary). Points are the remaining percentage of
// the best group scaled by 1+urgency, so quota about to reset is worth up to
// twice as much as the same quota resetting after the horizon, while an almost
// empty account can never win on urgency alone. Compare points only between
// accounts that report the same tier.
func (qv *QuotaView) SchedulingPointsAt(now time.Time) (points float64, tier spec.GroupTier, ok bool) {
	measured := false
	for _, t := range []spec.GroupTier{spec.GroupTierPrimary, spec.GroupTierAuxiliary} {
		g, rem, found := qv.bestGroupInTierAt(t, now)
		if !found {
			continue
		}
		measured = true
		if rem <= 0 {
			continue
		}
		return rem * (1 + g.ReplenishUrgencyAt(now)), t, true
	}
	if measured {
		return 0, spec.GroupTierPrimary, true
	}
	return 0, "", false
}
