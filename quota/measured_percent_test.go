// SPDX-License-Identifier: MIT

package quota

import "testing"

func TestHasMeasuredPercent(t *testing.T) {
	for _, status := range []string{"LIVE", "CACHED", "ESTIMATED", "RATE_LIMITED"} {
		if !HasMeasuredPercent(status) {
			t.Fatalf("%s must carry a measured percentage", status)
		}
	}
	for _, status := range []string{"", "UNKNOWN", "UNSUPPORTED", "ERROR"} {
		if HasMeasuredPercent(status) {
			t.Fatalf("%s must not claim a measured percentage", status)
		}
	}
}
