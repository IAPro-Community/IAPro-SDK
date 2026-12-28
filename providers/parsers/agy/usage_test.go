// SPDX-License-Identifier: MIT
package agy

import (
	"os"
	"testing"
	"time"
)

func TestQuotaTSV(t *testing.T) {
	b, err := os.ReadFile("testdata/partial.tsv")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 28, 12, 0, 10, 0, time.UTC)
	rows, ok := ParseQuotaTSV(string(b), now)
	if !ok || len(rows) != 2 || rows[0].Kind != "5h" || *rows[0].RemainingPercent != 0 || !rows[0].ResetTime.Equal(now.Add(65*time.Minute).Truncate(time.Minute)) || rows[1].Kind != "claude_weekly" || *rows[1].UsedPercent != 34.5 {
		t.Fatalf("%+v", rows)
	}
	for _, bad := range []string{"NaN", "+Inf", "-Inf", "", "bad"} {
		if items, ok := ParseQuotaTSV("Gemini\tweekly\t"+bad+"\t1h", now); ok || items != nil {
			t.Fatal(bad)
		}
	}
	if rows, ok := ParseQuotaTSV("Claude\tFive hour\t12%", now); !ok || len(rows) != 1 || rows[0].ResetTime != nil || rows[0].Kind != "claude_5h" {
		t.Fatalf("partial: %+v", rows)
	}
}
