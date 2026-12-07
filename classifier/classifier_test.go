// SPDX-License-Identifier: MIT
// Derived from IAPro Nexus; see NOTICE for source and copyright.

package classifier

import (
	"errors"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

func TestClassifyFailures(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		output       string
		wantKind     model.FailureKind
		wantDuration time.Duration
	}{
		{
			name:         "Rate limit 429 with minutes",
			err:          errors.New("exit status 1"),
			output:       "Error: 429 Too Many Requests. Rate limit reached. Try again in 37 minutes.",
			wantKind:     model.FailureRateLimit,
			wantDuration: 37 * time.Minute,
		},
		{
			name:         "Rate limit with seconds",
			err:          errors.New("exit status 1"),
			output:       "HTTP 429: You have exceeded your current quota. Retry in 45s.",
			wantKind:     model.FailureRateLimit,
			wantDuration: 45 * time.Second,
		},
		{
			name:         "Auth required",
			err:          errors.New("exit status 1"),
			output:       "Please run /login to authenticate with your Google account.",
			wantKind:     model.FailureAuth,
			wantDuration: 0,
		},
		{
			name:         "Quota out of credits",
			err:          errors.New("exit status 1"),
			output:       "Your credit balance is too low to complete this request.",
			wantKind:     model.FailureQuota,
			wantDuration: 0,
		},
		{
			name:         "Network failure",
			err:          errors.New("exit status 1"),
			output:       "dial tcp 142.250.190.46:443: connect: connection refused",
			wantKind:     model.FailureNetwork,
			wantDuration: 0,
		},
		{
			name:         "Provider 503 Overloaded",
			err:          errors.New("exit status 1"),
			output:       "HTTP 503 Service Unavailable: Model overloaded, please retry later.",
			wantKind:     model.FailureProvider,
			wantDuration: 0,
		},
		{
			name:         "Quota word in cache filename is not quota exhaustion",
			err:          errors.New("exit status 1"),
			output:       "failed to write usage.json quota cache",
			wantKind:     model.FailureUnknown,
			wantDuration: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := Classify(tc.err, tc.output)
			if res.Kind != tc.wantKind {
				t.Fatalf("expected kind %s, got %s", tc.wantKind, res.Kind)
			}
			if tc.wantDuration > 0 {
				if res.RetryAfter == nil || *res.RetryAfter != tc.wantDuration {
					t.Fatalf("expected retry after %v, got %v", tc.wantDuration, res.RetryAfter)
				}
			}
		})
	}
}

func TestRetryDurationBounds(t *testing.T) {
	for _, input := range []string{
		"retry in 9223372036854775807 seconds",
		"retry in 9999999999999999999999999 minutes",
		"retry in 3000000 hours",
		"retry in 5 milliseconds",
		"retry in 0 seconds",
	} {
		if got := ExtractRetryDuration(input); got != 0 {
			t.Errorf("%q: invalid retry returned %v", input, got)
		}
	}
	if got := ExtractRetryDuration("retry in 2 hours"); got != 2*time.Hour {
		t.Errorf("valid retry returned %v", got)
	}
}

func TestSuccessfulExitIsNotFailure(t *testing.T) {
	if got := Classify(nil, "rate limit exceeded in an example"); got.Kind != model.FailureNone {
		t.Fatal("successful command classified as provider failure")
	}
}

func TestProviderQuotaAndRateLimitDiagnostics(t *testing.T) {
	cases := []struct {
		name     string
		message  string
		wantKind model.FailureKind
	}{
		{"resource exhausted", "RESOURCE_EXHAUSTED: request limit reached", model.FailureRateLimit},
		{"usage limit reached", "You've reached your usage limit for this plan.", model.FailureRateLimit},
		{"limit reset hint", "Rate limited; the limit will reset in 2h.", model.FailureRateLimit},
		{"individual quota", "Individual quota reached. Please upgrade your subscription.", model.FailureQuota},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyMessage(tc.message); got.Kind != tc.wantKind {
				t.Fatalf("kind = %s, want %s", got.Kind, tc.wantKind)
			}
		})
	}
}

func TestExtractProviderResetWindows(t *testing.T) {
	cases := []struct {
		input string
		want  time.Duration
	}{
		{"Resets in 167h58m45s", 167*time.Hour + 58*time.Minute + 45*time.Second},
		{"Resets in 58m45s", 58*time.Minute + 45*time.Second},
		{"Resets in 45s", 45 * time.Second},
		{"Resets in 2h", 2 * time.Hour},
		{"Resets in a while", 0},
	}
	for _, tc := range cases {
		if got := ExtractRetryDuration(tc.input); got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.input, got, tc.want)
		}
	}
	if rel := ExtractRetryDuration("resets in 2h (full schedule resets at 5pm)"); rel != 2*time.Hour {
		t.Errorf("compound reset precedence = %v, want 2h", rel)
	}
}

func TestQuotaFailureCarriesResetAt(t *testing.T) {
	res := Classify(errors.New("exit status 1"), "Individual quota reached. Please upgrade your subscription. Resets in 167h58m45s.")
	if res.Kind != model.FailureQuota {
		t.Fatalf("kind = %s, want QUOTA", res.Kind)
	}
	if res.RetryAfter == nil || *res.RetryAfter <= 0 {
		t.Fatal("expected RetryAfter from the provider reset window")
	}
	if res.ResetAt == nil {
		t.Fatal("expected ResetAt from the provider reset window")
	}
	if delta := time.Until(*res.ResetAt); delta <= 0 || delta > 168*time.Hour {
		t.Fatalf("reset window = %v, want within (0, 168h]", delta)
	}
}

func TestProviderResetClocksAndMalformedHints(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// A local 15:30 reset on the next day is 21h30m away across spring DST.
	now := time.Date(2026, time.March, 7, 17, 0, 0, 0, loc)
	tests := []struct {
		input string
		want  time.Duration
	}{
		{"resets at 15:30", 21*time.Hour + 30*time.Minute},
		{"resets at 3 pm", 21 * time.Hour},
		{"resets at 12:345; retry in 10s", 10 * time.Second},
		{"resets at 13pm", 0},
		{"resets at 0 am", 0},
		{"resets at 24:00", 0},
		{"resets in 2hours; retry in 15s", 15 * time.Second},
		{"resets in 5h30ms; retry in 8s", 8 * time.Second},
		{"resets in 2H30M.", 2*time.Hour + 30*time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			if got := extractRetryDurationAt(tc.input, now); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
