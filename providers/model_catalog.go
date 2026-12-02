// SPDX-License-Identifier: MIT

package providers

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxCatalogModels   = 2048
	maxModelIDBytes    = 256
	maxModelLabelBytes = 1024
	maxModelOptions    = 32
)

var ErrModelCatalogEvidence = errors.New("model catalog evidence unavailable or invalid")

type ModelCatalogSource string

const (
	ModelCatalogBundled ModelCatalogSource = "BUNDLED"
	ModelCatalogAccount ModelCatalogSource = "ACCOUNT_OBSERVED"
)

// ModelChoice is a provider-listed option, not authorization to dispatch.
type ModelChoice struct {
	ID               string   `json:"id"`
	Label            string   `json:"label"`
	DefaultReasoning string   `json:"default_reasoning,omitempty"`
	ReasoningLevels  []string `json:"reasoning_levels,omitempty"`
}

// ModelCatalogObservation binds an already-obtained catalog to its source.
// Account is internal metadata. The host must establish identity before and
// after an account probe, and must authorize reading the observation.
type ModelCatalogObservation struct {
	ProviderID string
	Account    *Account
	Source     ModelCatalogSource
	ObservedAt time.Time
	Models     []ModelChoice
}

type ModelCatalogView struct {
	ProviderID string             `json:"provider_id"`
	Source     ModelCatalogSource `json:"source"`
	ObservedAt time.Time          `json:"observed_at"`
	Models     []ModelChoice      `json:"models"`
}

func validCatalogText(s string, maxBytes int) bool {
	return s != "" && strings.TrimSpace(s) == s && len(s) <= maxBytes &&
		utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) == -1
}

// ProjectModelCatalog produces a fresh, owner-scoped read model for a host's
// authorized account. Bundled data is deliberately not account evidence.
// Neither source proves quota, access, pricing or permission to execute.
func ProjectModelCatalog(account Account, observation ModelCatalogObservation, now time.Time, ttl time.Duration) (ModelCatalogView, error) {
	if account.Validate() != nil || observation.ProviderID != account.Scope.ProviderID ||
		now.IsZero() || observation.ObservedAt.IsZero() || observation.ObservedAt.After(now) ||
		ttl <= 0 || now.Sub(observation.ObservedAt) >= ttl ||
		len(observation.Models) > MaxCatalogModels {
		return ModelCatalogView{}, ErrModelCatalogEvidence
	}
	switch observation.Source {
	case ModelCatalogBundled:
		if observation.Account != nil {
			return ModelCatalogView{}, ErrModelCatalogEvidence
		}
	case ModelCatalogAccount:
		if observation.Account == nil || *observation.Account != account {
			return ModelCatalogView{}, ErrModelCatalogEvidence
		}
	default:
		return ModelCatalogView{}, ErrModelCatalogEvidence
	}
	out := ModelCatalogView{ProviderID: observation.ProviderID, Source: observation.Source,
		ObservedAt: observation.ObservedAt.UTC(), Models: make([]ModelChoice, 0, len(observation.Models))}
	seen := make(map[string]bool, len(observation.Models))
	for _, m := range observation.Models {
		if !validCatalogText(m.ID, maxModelIDBytes) || seen[m.ID] ||
			len(m.ReasoningLevels) > maxModelOptions {
			return ModelCatalogView{}, ErrModelCatalogEvidence
		}
		seen[m.ID] = true
		if m.Label == "" {
			m.Label = m.ID
		}
		if !validCatalogText(m.Label, maxModelLabelBytes) {
			return ModelCatalogView{}, ErrModelCatalogEvidence
		}
		options := make(map[string]bool, len(m.ReasoningLevels))
		for _, level := range m.ReasoningLevels {
			if !validCatalogText(level, maxModelIDBytes) || options[level] {
				return ModelCatalogView{}, ErrModelCatalogEvidence
			}
			options[level] = true
		}
		if m.DefaultReasoning != "" {
			if !validCatalogText(m.DefaultReasoning, maxModelIDBytes) ||
				(len(options) > 0 && !options[m.DefaultReasoning]) {
				return ModelCatalogView{}, ErrModelCatalogEvidence
			}
		}
		m.ReasoningLevels = slices.Clone(m.ReasoningLevels)
		out.Models = append(out.Models, m)
	}
	return out, nil
}
