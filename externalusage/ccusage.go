// Package externalusage decodes already acquired, user-authorized tool reports.
// It neither launches third-party executables nor reads local credentials.
package externalusage

import (
	"encoding/json"
	"errors"
	"sort"
	"time"
)

const maxReportBytes = 4 << 20
const maxDailyRows = 3660

// DailyUsage is an unattributed aggregate, not a quota or billing observation.
// Counters retain the source's semantics and are not added together by the SDK.
type DailyUsage struct {
	Agent               string `json:"agent"`
	Date                string `json:"date"`
	InputTokens         *int64 `json:"input_tokens,omitempty"`
	OutputTokens        *int64 `json:"output_tokens,omitempty"`
	CacheReadTokens     *int64 `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens *int64 `json:"cache_creation_tokens,omitempty"`
	ReasoningTokens     *int64 `json:"reasoning_tokens,omitempty"`
	TotalTokens         *int64 `json:"total_tokens,omitempty"`
}

type dailyRow struct {
	Date                string `json:"date"`
	Period              string `json:"period"`
	Agent               string `json:"agent"`
	InputTokens         *int64 `json:"inputTokens"`
	OutputTokens        *int64 `json:"outputTokens"`
	CacheReadTokens     *int64 `json:"cacheReadTokens"`
	CacheCreationTokens *int64 `json:"cacheCreationTokens"`
	ReasoningTokens     *int64 `json:"reasoningOutputTokens"`
	TotalTokens         *int64 `json:"totalTokens"`
}

// ParseCCUsageDaily accepts focused daily JSON reports, or the unified
// aggregate when agent is "all". The caller must know the acquisition source;
// this function does not verify account identity or infer work attribution.
// Do not merge these mutable aggregates with invocation-level records.
// Cost fields are deliberately ignored until price provenance is verified.
func ParseCCUsageDaily(data []byte, agent string) ([]DailyUsage, error) {
	switch agent {
	case "all", "claude", "codex", "gemini", "opencode":
	default:
		return nil, errors.New("unsupported external usage agent")
	}
	if len(data) == 0 || len(data) > maxReportBytes {
		return nil, errors.New("external usage report size out of bounds")
	}
	var report struct {
		Daily *[]dailyRow `json:"daily"`
	}
	if err := json.Unmarshal(data, &report); err != nil || report.Daily == nil || len(*report.Daily) > maxDailyRows {
		return nil, errors.New("invalid external daily usage report")
	}
	rows := make([]DailyUsage, 0, len(*report.Daily))
	seen := make(map[string]bool, len(*report.Daily))
	for _, row := range *report.Daily {
		date := row.Date
		if agent == "all" {
			if row.Agent != "all" || row.Date != "" {
				return nil, errors.New("expected unified daily aggregate")
			}
			date = row.Period
		} else if row.Period != "" || (row.Agent != "" && row.Agent != agent) {
			return nil, errors.New("expected focused daily aggregate")
		}
		parsed, err := time.Parse("2006-01-02", date)
		if err != nil || parsed.Year() < 2000 || seen[date] {
			return nil, errors.New("invalid or duplicate daily usage date")
		}
		seen[date] = true
		hasTokens := false
		for _, metric := range []*int64{row.InputTokens, row.OutputTokens, row.CacheReadTokens, row.CacheCreationTokens, row.ReasoningTokens, row.TotalTokens} {
			if metric != nil {
				if *metric < 0 {
					return nil, errors.New("negative external token count")
				}
				hasTokens = true
			}
		}
		if !hasTokens {
			return nil, errors.New("daily usage row has no token evidence")
		}
		rows = append(rows, DailyUsage{
			Agent: agent, Date: date, InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
			CacheReadTokens: row.CacheReadTokens, CacheCreationTokens: row.CacheCreationTokens,
			ReasoningTokens: row.ReasoningTokens, TotalTokens: row.TotalTokens,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Date < rows[j].Date })
	return rows, nil
}
