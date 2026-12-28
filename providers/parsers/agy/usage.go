// SPDX-License-Identifier: MIT
// Package agy normalizes quota evidence from AGY CLI output without I/O.
package agy

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

// ParseQuotaTSV retains partial results. An absent window is not a measured zero.
func ParseQuotaTSV(output string, now time.Time) ([]model.UsageWindow, bool) {
	var rows []model.UsageWindow
	for _, line := range strings.Split(output, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		group, label := strings.ToLower(strings.TrimSpace(parts[0])), strings.ToLower(parts[1])
		if group == "" {
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(parts[2]), "%"), 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			continue
		}
		left := min(100, max(0, value))
		used := 100 - left
		w := model.UsageWindow{RemainingPercent: &left, UsedPercent: &used, Group: "gemini"}
		switch {
		case strings.Contains(label, "five hour") || strings.Contains(label, "5h"):
			w.Kind = "5h"
		case strings.Contains(label, "weekly"):
			w.Kind = "weekly"
		default:
			continue
		}
		if strings.Contains(group, "claude") || strings.Contains(group, "gpt") {
			w.Group = "claude_gpt"
			w.Kind = "claude_" + w.Kind
		}
		if len(parts) > 3 {
			raw := strings.TrimSpace(parts[3])
			w.ResetTime = ParseResetTime(raw, now)
			w.ResetDescription = raw
			if t, err := time.Parse(time.RFC3339, raw); err == nil {
				d := t.Sub(now)
				switch {
				case d <= 0:
					w.ResetDescription = "Quota available"
				case d >= time.Hour:
					w.ResetDescription = fmt.Sprintf("Refreshes in %dh %dm", d/time.Hour, d%time.Hour/time.Minute)
				default:
					w.ResetDescription = fmt.Sprintf("Refreshes in %dm", d/time.Minute)
				}
			}
		}
		rows = append(rows, w)
	}
	return rows, len(rows) != 0
}

var countdown = regexp.MustCompile(`(?i)^refreshes in\s+(?:(\d{1,4})d)?\s*(?:(\d{1,5})h)?\s*(?:(\d{1,7})m)?$`)

// ParseResetTime accepts future RFC3339 timestamps and minute-precision countdowns.
func ParseResetTime(raw string, now time.Time) *time.Time {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		if t.After(now) {
			return &t
		}
		return nil
	}
	m := countdown.FindStringSubmatch(raw)
	if m == nil {
		return nil
	}
	var d time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute} {
		n, _ := strconv.Atoi(m[i+1])
		d += time.Duration(n) * unit
	}
	if d <= 0 {
		return nil
	}
	t := now.Add(d).UTC().Truncate(time.Minute)
	return &t
}
