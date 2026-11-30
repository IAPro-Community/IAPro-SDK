package cost

import (
	"errors"
	"math"
	"time"
)

// EvidenceKind describes the source quality of an observation. It is a
// provider-neutral projection only; hosts retain persistence and billing
// policy.
type EvidenceKind string

const (
	ProviderReported      EvidenceKind = "PROVIDER_REPORTED"
	APIEquivalentEstimate EvidenceKind = "API_EQUIVALENT_ESTIMATE"
	Inferred              EvidenceKind = "INFERRED"
	Unclassified          EvidenceKind = "UNKNOWN"
)

// TokenUsage preserves absent token metrics as nil. A pointer to zero is an
// observed zero and must not be conflated with a missing measurement.
type TokenUsage struct {
	Input       *int64 `json:"input_tokens,omitempty"`
	CachedInput *int64 `json:"cached_input_tokens,omitempty"`
	Output      *int64 `json:"output_tokens,omitempty"`
	Reasoning   *int64 `json:"reasoning_tokens,omitempty"`
}

// EvidenceObservation is a read-model input. Attribution keys are host-owned
// opaque dimensions (for example run, invocation, or profile IDs); the SDK
// neither interprets nor persists them.
type EvidenceObservation struct {
	ID                    string            `json:"id"`
	Kind                  EvidenceKind      `json:"kind"`
	MicroUSD              *int64            `json:"cost_microusd,omitempty"`
	Tokens                TokenUsage        `json:"tokens"`
	DurationMS            *int64            `json:"duration_ms,omitempty"`
	TTFTMS                *int64            `json:"ttft_ms,omitempty"`
	OutputTokensPerSecond *float64          `json:"output_tokens_per_second,omitempty"`
	Provider              string            `json:"provider,omitempty"`
	Model                 string            `json:"model,omitempty"`
	Source                string            `json:"source,omitempty"`
	Status                string            `json:"status,omitempty"`
	Attribution           map[string]string `json:"attribution,omitempty"`
	ObservedAt            time.Time         `json:"observed_at,omitempty"`
}

// EvidenceProjection separates every cost class and retains whether any
// evidence exists. Nil token totals mean no observation supplied that metric.
type EvidenceProjection struct {
	ObservationCount             int64    `json:"observation_count"`
	KnownCostObservations        int64    `json:"known_cost_observations"`
	UnknownCostObservations      int64    `json:"unknown_cost_observations"`
	ProviderReportedCount        int64    `json:"provider_reported_observations"`
	APIEquivalentEstimateCount   int64    `json:"api_equivalent_estimate_observations"`
	InferredCount                int64    `json:"inferred_observations"`
	UnclassifiedCount            int64    `json:"unclassified_observations"`
	ReportedCostObservations     int64    `json:"reported_cost_observations"`
	EquivalentCostObservations   int64    `json:"equivalent_cost_observations"`
	InferredCostObservations     int64    `json:"inferred_cost_observations"`
	UnclassifiedCostObservations int64    `json:"unclassified_cost_observations"`
	ProviderReportedMicroUSD     int64    `json:"provider_reported_microusd"`
	APIEquivalentMicroUSD        int64    `json:"api_equivalent_microusd"`
	InferredMicroUSD             int64    `json:"inferred_microusd"`
	UnclassifiedMicroUSD         int64    `json:"unclassified_microusd"`
	InputTokens                  *int64   `json:"input_tokens,omitempty"`
	CachedInputTokens            *int64   `json:"cached_input_tokens,omitempty"`
	OutputTokens                 *int64   `json:"output_tokens,omitempty"`
	ReasoningTokens              *int64   `json:"reasoning_tokens,omitempty"`
	DurationMS                   *int64   `json:"duration_ms,omitempty"`
	AvgTTFTMS                    *float64 `json:"avg_ttft_ms,omitempty"`
	AvgOutputTokensPerSecond     *float64 `json:"avg_output_tokens_per_second,omitempty"`
}

// ProjectEvidence summarizes observations without turning missing evidence
// into zero and without combining estimated or inferred spend with reported
// spend. Duplicate IDs, invalid kinds, negative values, non-finite metrics,
// and overflow are rejected.
func ProjectEvidence(observations []EvidenceObservation) (EvidenceProjection, error) {
	out := EvidenceProjection{ObservationCount: int64(len(observations))}
	seen := make(map[string]struct{}, len(observations))
	var ttftSum, throughputSum float64
	var ttftCount, throughputCount int64
	for _, observation := range observations {
		if observation.ID == "" {
			return EvidenceProjection{}, errors.New("missing cost observation ID")
		}
		if _, ok := seen[observation.ID]; ok {
			return EvidenceProjection{}, errors.New("duplicate cost observation ID")
		}
		seen[observation.ID] = struct{}{}
		if err := addMetric(&out.InputTokens, observation.Tokens.Input); err != nil {
			return EvidenceProjection{}, err
		}
		if err := addMetric(&out.CachedInputTokens, observation.Tokens.CachedInput); err != nil {
			return EvidenceProjection{}, err
		}
		if err := addMetric(&out.OutputTokens, observation.Tokens.Output); err != nil {
			return EvidenceProjection{}, err
		}
		if err := addMetric(&out.ReasoningTokens, observation.Tokens.Reasoning); err != nil {
			return EvidenceProjection{}, err
		}
		if observation.DurationMS != nil {
			if *observation.DurationMS < 0 {
				return EvidenceProjection{}, errors.New("negative duration")
			}
			if err := addMetric(&out.DurationMS, observation.DurationMS); err != nil {
				return EvidenceProjection{}, err
			}
		}
		if observation.TTFTMS != nil {
			if *observation.TTFTMS < 0 {
				return EvidenceProjection{}, errors.New("negative time to first token")
			}
			ttftSum += float64(*observation.TTFTMS)
			if math.IsInf(ttftSum, 0) {
				return EvidenceProjection{}, errors.New("time to first token overflow")
			}
			ttftCount++
		}
		if observation.OutputTokensPerSecond != nil {
			value := *observation.OutputTokensPerSecond
			if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
				return EvidenceProjection{}, errors.New("invalid output throughput")
			}
			throughputSum += value
			if math.IsInf(throughputSum, 0) {
				return EvidenceProjection{}, errors.New("throughput overflow")
			}
			throughputCount++
		}
		if observation.MicroUSD == nil {
			out.UnknownCostObservations++
		} else {
			if *observation.MicroUSD < 0 {
				return EvidenceProjection{}, errors.New("negative cost observation")
			}
			out.KnownCostObservations++
		}
		target, count := costEvidenceTarget(&out, observation.Kind)
		if target == nil {
			return EvidenceProjection{}, errors.New("invalid cost evidence kind")
		}
		*count = *count + 1
		if observation.MicroUSD != nil {
			incrementCostEvidenceCount(&out, observation.Kind)
			if *observation.MicroUSD > math.MaxInt64-*target {
				return EvidenceProjection{}, errors.New("cost overflow")
			}
			*target += *observation.MicroUSD
		}
	}
	if ttftCount > 0 {
		average := ttftSum / float64(ttftCount)
		out.AvgTTFTMS = &average
	}
	if throughputCount > 0 {
		average := throughputSum / float64(throughputCount)
		out.AvgOutputTokensPerSecond = &average
	}
	return out, nil
}

func incrementCostEvidenceCount(out *EvidenceProjection, kind EvidenceKind) {
	switch kind {
	case ProviderReported:
		out.ReportedCostObservations++
	case APIEquivalentEstimate:
		out.EquivalentCostObservations++
	case Inferred:
		out.InferredCostObservations++
	case Unclassified:
		out.UnclassifiedCostObservations++
	}
}

func costEvidenceTarget(out *EvidenceProjection, kind EvidenceKind) (*int64, *int64) {
	switch kind {
	case ProviderReported:
		return &out.ProviderReportedMicroUSD, &out.ProviderReportedCount
	case APIEquivalentEstimate:
		return &out.APIEquivalentMicroUSD, &out.APIEquivalentEstimateCount
	case Inferred:
		return &out.InferredMicroUSD, &out.InferredCount
	case Unclassified:
		return &out.UnclassifiedMicroUSD, &out.UnclassifiedCount
	default:
		return nil, nil
	}
}

func addMetric(total **int64, value *int64) error {
	if value == nil {
		return nil
	}
	if *value < 0 {
		return errors.New("negative metric")
	}
	if *total == nil {
		zero := int64(0)
		*total = &zero
	}
	if *value > math.MaxInt64-**total {
		return errors.New("metric overflow")
	}
	**total += *value
	return nil
}
