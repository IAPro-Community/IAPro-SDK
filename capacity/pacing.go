// SPDX-License-Identifier: MIT
// Derived from IAPro Nexus; see NOTICE.

package capacitymonitor

import "time"

// DetermineCollectionInterval calculates the appropriate collection interval based
// on current capacity state and backoff history. Degraded states poll faster;
// failures back off progressively; low-power hosts poll rarely. A positive
// probeMinInterval always wins as a floor so probes are never hammered.
// Activity/power inputs stay false until the host detects them.
//
// The host owns the polling loop; this function owns only the cadence policy.
func DetermineCollectionInterval(
	state State,
	activeActivity bool,
	lowPower bool,
	consecutiveFailures int,
	probeMinInterval time.Duration,
) time.Duration {
	var interval time.Duration

	switch {
	case lowPower:
		interval = 5 * time.Minute
	case consecutiveFailures > 0:
		switch consecutiveFailures {
		case 1:
			interval = 1 * time.Minute
		case 2:
			interval = 2 * time.Minute
		case 3:
			interval = 5 * time.Minute
		default:
			interval = 15 * time.Minute
		}
	case state == StateWarning || state == StateCritical:
		interval = 45 * time.Second
	case activeActivity:
		interval = 60 * time.Second
	default:
		// Healthy, idle, recovered, unknown — and EXHAUSTED: a depleted quota
		// is terminal-stable, so hammering a rate-limited provider buys nothing.
		// Renewal is still caught on the next slow pass, and the live
		// QuotaDropMonitor path (1m ticker) covers fast alerting meanwhile.
		interval = 10 * time.Minute
	}

	if probeMinInterval > 0 && interval < probeMinInterval {
		interval = probeMinInterval
	}

	return interval
}
