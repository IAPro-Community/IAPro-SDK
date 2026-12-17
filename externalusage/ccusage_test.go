package externalusage

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseCCUsageDaily(t *testing.T) {
	raw := []byte(`{"daily":[{"date":"2026-12-17","inputTokens":0,"cacheReadTokens":9,"outputTokens":3,"costUSD":12,"metadata":{"path":"private"}},{"date":"2026-12-16","totalTokens":14}],"totals":{"totalTokens":26}}`)
	rows, err := ParseCCUsageDaily(raw, "codex")
	if err != nil || len(rows) != 2 {
		t.Fatalf("unexpected report: %+v, %v", rows, err)
	}
	if rows[0].Date != "2026-12-16" || rows[0].InputTokens != nil || rows[1].InputTokens == nil || *rows[1].InputTokens != 0 || rows[1].TotalTokens != nil {
		t.Fatalf("missing/zero evidence or order lost: %+v", rows)
	}
	encoded, err := json.Marshal(rows)
	if err != nil || strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "cost") {
		t.Fatalf("unexpected data export: %s, %v", encoded, err)
	}
	rows, err = ParseCCUsageDaily([]byte(`{"daily":[{"period":"2026-12-17","agent":"all","inputTokens":4}]}`), "all")
	if err != nil || len(rows) != 1 || rows[0].Agent != "all" {
		t.Fatalf("unified report not parsed: %+v, %v", rows, err)
	}
}

func TestParseCCUsageDailyRejectsInvalidEvidence(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"daily":null}`,
		`{"daily":[{"date":"2026-02-31","inputTokens":1}]}`,
		`{"daily":[{"date":"2026-12-17","inputTokens":-1}]}`,
		`{"daily":[{"date":"2026-12-17","totalCost":1}]}`,
		`{"daily":[{"date":"2026-12-17","inputTokens":1},{"date":"2026-12-17","inputTokens":2}]}`,
		`{"daily":[{"period":"2026-12-17","agent":"all","inputTokens":1}]}`,
	} {
		if _, err := ParseCCUsageDaily([]byte(raw), "codex"); err == nil {
			t.Errorf("accepted invalid report: %s", raw)
		}
	}
}
