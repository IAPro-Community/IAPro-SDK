package cost

import (
	"math"
	"testing"
	"time"
)

func TestProjectEvidenceKeepsClassesAndMissingValuesSeparate(t *testing.T) {
	zero, reported, equivalent, inferred, tokenCount, duration, ttft, throughput := int64(0), int64(120), int64(40), int64(5), int64(17), int64(900), int64(120), 12.5
	observations := []EvidenceObservation{
		{ID: "reported", Kind: ProviderReported, MicroUSD: &zero, Tokens: TokenUsage{Input: &tokenCount}, DurationMS: &duration, TTFTMS: &ttft, OutputTokensPerSecond: &throughput, Provider: "codex", Model: "m", Source: "provider", Attribution: map[string]string{"run": "r1"}, ObservedAt: time.Unix(10, 0)},
		{ID: "equivalent", Kind: APIEquivalentEstimate, MicroUSD: &equivalent},
		{ID: "inferred", Kind: Inferred, MicroUSD: &inferred},
		{ID: "unclassified", Kind: Unclassified, MicroUSD: &reported},
		{ID: "unknown", Kind: ProviderReported},
	}
	projection, err := ProjectEvidence(observations)
	if err != nil {
		t.Fatal(err)
	}
	if projection.ObservationCount != 5 || projection.KnownCostObservations != 4 || projection.UnknownCostObservations != 1 {
		t.Fatalf("observation counts: %+v", projection)
	}
	if projection.ProviderReportedCount != 2 || projection.APIEquivalentEstimateCount != 1 || projection.InferredCount != 1 || projection.UnclassifiedCount != 1 {
		t.Fatalf("evidence counts: %+v", projection)
	}
	if projection.ReportedCostObservations != 1 || projection.EquivalentCostObservations != 1 || projection.InferredCostObservations != 1 || projection.UnclassifiedCostObservations != 1 {
		t.Fatalf("known evidence counts: %+v", projection)
	}
	if projection.ProviderReportedMicroUSD != 0 || projection.APIEquivalentMicroUSD != equivalent || projection.InferredMicroUSD != inferred || projection.UnclassifiedMicroUSD != reported {
		t.Fatalf("cost classes were combined: %+v", projection)
	}
	if projection.InputTokens == nil || *projection.InputTokens != tokenCount || projection.CachedInputTokens != nil || projection.OutputTokens != nil || projection.DurationMS == nil || *projection.DurationMS != duration {
		t.Fatalf("missing token/latency evidence was coerced: %+v", projection)
	}
	if projection.AvgTTFTMS == nil || *projection.AvgTTFTMS != float64(ttft) || projection.AvgOutputTokensPerSecond == nil || *projection.AvgOutputTokensPerSecond != throughput {
		t.Fatalf("performance evidence lost: %+v", projection)
	}
}

func TestProjectEvidenceEmptyAndZeroRemainDistinct(t *testing.T) {
	empty, err := ProjectEvidence(nil)
	if err != nil || empty.ObservationCount != 0 || empty.InputTokens != nil {
		t.Fatalf("empty projection: %+v %v", empty, err)
	}
	zero := int64(0)
	observed, err := ProjectEvidence([]EvidenceObservation{{ID: "zero", Kind: ProviderReported, MicroUSD: &zero, Tokens: TokenUsage{Input: &zero}}})
	if err != nil || observed.InputTokens == nil || *observed.InputTokens != 0 || observed.KnownCostObservations != 1 {
		t.Fatalf("observed zeros lost: %+v %v", observed, err)
	}
}

func TestProjectEvidenceRejectsInvalidAndOverflowingInput(t *testing.T) {
	max := int64(math.MaxInt64)
	positive := int64(1)
	bad := []struct {
		name string
		rows []EvidenceObservation
	}{
		{"empty ID", []EvidenceObservation{{Kind: ProviderReported}}},
		{"duplicate ID", []EvidenceObservation{{ID: "x", Kind: ProviderReported}, {ID: "x", Kind: ProviderReported}}},
		{"invalid kind", []EvidenceObservation{{ID: "x", Kind: "ESTIMATE"}}},
		{"negative cost", []EvidenceObservation{{ID: "x", Kind: ProviderReported, MicroUSD: ptr(int64(-1))}}},
		{"cost overflow", []EvidenceObservation{{ID: "x", Kind: ProviderReported, MicroUSD: &max}, {ID: "y", Kind: ProviderReported, MicroUSD: &positive}}},
		{"negative token metric", []EvidenceObservation{{ID: "x", Kind: ProviderReported, Tokens: TokenUsage{Output: ptr(int64(-1))}}}},
		{"negative duration", []EvidenceObservation{{ID: "x", Kind: ProviderReported, DurationMS: ptr(int64(-1))}}},
		{"invalid throughput", []EvidenceObservation{{ID: "x", Kind: ProviderReported, OutputTokensPerSecond: ptr(math.Inf(1))}}},
		{"throughput overflow", []EvidenceObservation{{ID: "x", Kind: ProviderReported, OutputTokensPerSecond: ptr(math.MaxFloat64)}, {ID: "y", Kind: ProviderReported, OutputTokensPerSecond: ptr(math.MaxFloat64)}}},
	}
	for _, test := range bad {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ProjectEvidence(test.rows); err == nil {
				t.Fatal("invalid evidence accepted")
			}
		})
	}
}

func ptr[T any](value T) *T { return &value }
