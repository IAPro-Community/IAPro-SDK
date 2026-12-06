// SPDX-License-Identifier: MIT
// Derived from IAPro Nexus; see NOTICE for source and copyright.

package classifier

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

var (
	rateLimitPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(rate[ -]?limit(ed)?|too many requests|http 429|status 429)\b`),
		regexp.MustCompile(`(?i)\b(quota exceeded|usage limit reached|exceeded your current quota)\b`),
		regexp.MustCompile(`(?i)\b(capacity reached|temporarily rate-limited)\b`),
		// Provider diagnostics observed by Nexus terminal adapters.
		regexp.MustCompile(`(?i)\bresource_exhausted\b`),
		regexp.MustCompile(`(?i)\byou'?ve (?:hit|reached) your usage limit\b`),
		regexp.MustCompile(`(?i)\blimit will reset (?:at|in)\b`),
	}

	authPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(auth(entication)? required|unauthorized|http 401|status 401)\b`),
		regexp.MustCompile(`(?i)\b(token expired|session expired|invalid token|invalid api key)\b`),
		regexp.MustCompile(`(?i)\b(please login|run .*login|not logged in)\b`),
		regexp.MustCompile(`(?i)\b(access denied|permission denied|forbidden|http 403)\b`),
	}

	quotaExhaustedPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(insufficient credits|out of credits|balance too low|billing limit)\b`),
		regexp.MustCompile(`(?i)\b(credit balance is too low|plan quota exhausted)\b`),
		regexp.MustCompile(`(?i)\bindividual quota reached\b`),
		regexp.MustCompile(`(?i)\bplease upgrade your subscription\b`),
	}

	networkPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(connection refused|network unreachable|dial tcp|no route to host)\b`),
		regexp.MustCompile(`(?i)\b(tls handshake timeout|i/o timeout|connection reset by peer)\b`),
	}

	providerErrorPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(internal server error|http 500|http 502|http 503|http 504)\b`),
		regexp.MustCompile(`(?i)\b(service unavailable|bad gateway|gateway timeout|model overloaded)\b`),
	}

	// modelUnsupportedPatterns detect a model the account cannot use. The text
	// comes from provider CLIs; the fix is another model, not a retry.
	modelUnsupportedPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bis not supported when using codex\b`),
		regexp.MustCompile(`(?i)\b(?:unknown|unsupported) model\b`),
		regexp.MustCompile(`(?i)\bmodel\b[^\n]{0,160}\b(?:is not supported|not supported for|does not exist|not found)\b`),
	}

	retrySecondsRegex = regexp.MustCompile(`(?i)(?:retry|try again|wait)\s+(?:in|after)?\s*(\d+)\s*(?:seconds?|secs?|s)\b`)
	retryMinutesRegex = regexp.MustCompile(`(?i)(?:retry|try again|wait)\s+(?:in|after)?\s*(\d+)\s*(?:minutes?|mins?|m)\b`)
	retryHoursRegex   = regexp.MustCompile(`(?i)(?:retry|try again|wait)\s+(?:in|after)?\s*(\d+)\s*(?:hours?|hrs?|h)\b`)

	// resetCompoundRegex matches a provider window reset expressed as a
	// duration ("resets in 5h30m"). resetAbsoluteTimeRegex matches a clock
	// time ("resets at 15:30" or "resets at 3pm"), which is resolved against
	// the local day and rolls to tomorrow when the instant has already passed.
	resetCompoundRegex     = regexp.MustCompile(`(?i)\bresets?\s+in\s+((?:\d+h)?(?:\d+m)?(?:\d+s)?)\b`)
	resetAbsoluteTimeRegex = regexp.MustCompile(`(?i)\bresets?\s+(?:at|@)\s+(\d{1,2})(?::(\d{2}))?(?:[ \t]*(am|pm))?(?:$|[[:space:],.;)\]}!?])`)
)

// Classify inspects an error and output log to determine the failure kind and retry parameters.
func Classify(err error, output string) model.Failure {
	if err == nil {
		return model.Failure{Kind: model.FailureNone}
	}
	return classifyText(err.Error() + "\n" + output)
}

// ClassifyMessage classifies provider diagnostics that arrive without an error
// value, such as a failed structured turn event. The text is never echoed back.
func ClassifyMessage(message string) model.Failure {
	return classifyText(message)
}

func classifyText(combined string) model.Failure {
	if strings.TrimSpace(combined) == "" {
		return model.Failure{Kind: model.FailureNone}
	}

	// 0. Check Model Unsupported
	for _, p := range modelUnsupportedPatterns {
		if p.MatchString(combined) {
			return model.Failure{
				Kind:    model.FailureModelUnsupported,
				Message: "Requested model is not supported by this account",
			}
		}
	}

	// 1. Check Rate Limit
	for _, p := range rateLimitPatterns {
		if p.MatchString(combined) {
			dur := ExtractRetryDuration(combined)
			var resetAt *time.Time
			if dur > 0 {
				t := time.Now().Add(dur)
				resetAt = &t
			}
			return model.Failure{
				Kind:       model.FailureRateLimit,
				Message:    "Rate limit exceeded on provider",
				RetryAfter: &dur,
				ResetAt:    resetAt,
			}
		}
	}

	// 2. Check Quota Exhaustion. A declared reset time is evidence for a
	// cooldown: retrying before the window replenishes cannot succeed.
	for _, p := range quotaExhaustedPatterns {
		if p.MatchString(combined) {
			dur := ExtractRetryDuration(combined)
			var retryAfter *time.Duration
			var resetAt *time.Time
			if dur > 0 {
				retryAfter = &dur
				t := time.Now().Add(dur)
				resetAt = &t
			}
			return model.Failure{
				Kind:       model.FailureQuota,
				Message:    "Account quota / credit limit reached",
				RetryAfter: retryAfter,
				ResetAt:    resetAt,
			}
		}
	}

	// 3. Check Auth Failure
	for _, p := range authPatterns {
		if p.MatchString(combined) {
			return model.Failure{
				Kind:    model.FailureAuth,
				Message: "Authentication required or credentials expired",
			}
		}
	}

	// 4. Check Network Failure
	for _, p := range networkPatterns {
		if p.MatchString(combined) {
			return model.Failure{
				Kind:    model.FailureNetwork,
				Message: "Network connection failure to AI provider",
			}
		}
	}

	// 5. Check Provider Transient Error
	for _, p := range providerErrorPatterns {
		if p.MatchString(combined) {
			return model.Failure{
				Kind:    model.FailureProvider,
				Message: "AI provider service unavailable or overloaded",
			}
		}
	}

	return model.Failure{
		Kind:    model.FailureUnknown,
		Message: "CLI command returned non-zero exit",
	}
}

// ExtractRetryDuration attempts to parse retry cooldown intervals from error
// messages. Provider quota-window resets are parsed before ordinary retry
// hints, because they describe the real replenishment instant.
func ExtractRetryDuration(s string) time.Duration {
	return extractRetryDurationAt(s, time.Now())
}

func extractRetryDurationAt(s string, now time.Time) time.Duration {
	for _, match := range resetCompoundRegex.FindAllStringSubmatch(s, -1) {
		if duration, err := time.ParseDuration(strings.ToLower(match[1])); err == nil && duration > 0 {
			return duration
		}
	}
	for _, match := range resetAbsoluteTimeRegex.FindAllStringSubmatch(s, -1) {
		hour, hourErr := strconv.Atoi(match[1])
		minute, minuteErr := 0, error(nil)
		if match[2] != "" {
			minute, minuteErr = strconv.Atoi(match[2])
		}
		if hourErr == nil && minuteErr == nil {
			if match[3] != "" && (hour < 1 || hour > 12) {
				continue
			}
			switch strings.ToLower(match[3]) {
			case "pm":
				if hour < 12 {
					hour += 12
				}
			case "am":
				if hour == 12 {
					hour = 0
				}
			}
			if hour >= 0 && hour < 24 && minute >= 0 && minute < 60 {
				candidate := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
				if !candidate.After(now) {
					candidate = time.Date(now.Year(), now.Month(), now.Day()+1, hour, minute, 0, 0, now.Location())
				}
				return candidate.Sub(now)
			}
		}
	}
	for _, unit := range []struct {
		pattern *regexp.Regexp
		scale   time.Duration
	}{
		{retrySecondsRegex, time.Second},
		{retryMinutesRegex, time.Minute},
		{retryHoursRegex, time.Hour},
	} {
		if m := unit.pattern.FindStringSubmatch(s); len(m) > 1 {
			val, err := strconv.ParseUint(m[1], 10, 64)
			if err != nil || val == 0 || val > uint64(math.MaxInt64/int64(unit.scale)) {
				return 0
			}
			return time.Duration(val) * unit.scale
		}
	}
	return 0
}
