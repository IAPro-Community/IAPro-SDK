// SPDX-License-Identifier: MIT
// Pure cooldown precedence engine adapted from IAPro Nexus internal/core/cooldown; see NOTICE.

// Package cooldown provides deterministic, host-store-backed account cooldown
// decisions without coupling to files, databases, or provider execution.
package cooldown

import (
	"context"
	"sync"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

// DefaultHeuristicDuration is the fallback cooldown applied when a failure
// carries neither an authoritative reset timestamp nor a retry-after hint.
const DefaultHeuristicDuration = 15 * time.Minute

// Source ranks how authoritative a cooldown deadline is.
// Higher values win when deciding whether an incoming signal may update or
// shorten an existing active cooldown.
type Source string

const (
	SourceHeuristic  Source = "HEURISTIC"
	SourceRetryAfter Source = "RETRY_AFTER"
	SourceResetAt    Source = "RESET_AT"
)

func sourceRank(s Source) int {
	switch s {
	case SourceResetAt:
		return 3
	case SourceRetryAfter:
		return 2
	case SourceHeuristic:
		return 1
	default:
		return 0
	}
}

// Entry represents a persisted cooldown record scoped to a single account.
type Entry struct {
	Scope     model.AccountScope `json:"scope"`
	Reason    model.FailureKind  `json:"reason"`
	Source    Source             `json:"source"`
	Until     time.Time          `json:"until"`
	UpdatedAt time.Time          `json:"updated_at"`
}

// FailureSignal carries normalized failure timing produced by classifier or a
// provider adapter.
type FailureSignal struct {
	Scope             model.AccountScope
	Reason            model.FailureKind
	ResetAt           *time.Time
	RetryAfter        *time.Duration
	HeuristicDuration time.Duration
}

// Store is the host-owned persistence port for cooldown entries.
type Store interface {
	Get(ctx context.Context, key string) (Entry, bool, error)
	Put(ctx context.Context, key string, entry Entry) error
	Delete(ctx context.Context, key string) error
}

// IsActive reports whether entry blocks automatic selection at now.
func IsActive(entry Entry, now time.Time) bool {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return !entry.Until.IsZero() && now.Before(entry.Until)
}

// Decide evaluates whether incoming should replace existing according to the
// strict precedence rule: ResetAt > RetryAfter > Heuristic.
// A heuristic signal never shortens an active authoritative cooldown.
func Decide(existing *Entry, incoming FailureSignal, now time.Time) (Entry, bool) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	until, src, ok := computeDeadline(incoming, now)
	if !ok {
		return Entry{}, false
	}
	candidate := Entry{
		Scope:     incoming.Scope,
		Reason:    incoming.Reason,
		Source:    src,
		Until:     until,
		UpdatedAt: now,
	}
	if existing == nil || !IsActive(*existing, now) {
		return candidate, true
	}
	// Never shorten an active authoritative cooldown with a weaker signal.
	if sourceRank(src) < sourceRank(existing.Source) {
		if until.After(existing.Until) {
			return candidate, true
		}
		return *existing, false
	}
	// Same-authority or stronger signal replaces when it changes the deadline
	// forward (or supplies an explicit authoritative ResetAt).
	if src == SourceResetAt && existing.Source != SourceResetAt {
		return candidate, true
	}
	if until.After(existing.Until) {
		return candidate, true
	}
	if src == SourceResetAt && !until.Equal(existing.Until) {
		return candidate, true
	}
	return *existing, false
}

func computeDeadline(sig FailureSignal, now time.Time) (time.Time, Source, bool) {
	if sig.ResetAt != nil && sig.ResetAt.After(now) {
		return sig.ResetAt.UTC(), SourceResetAt, true
	}
	if sig.RetryAfter != nil && *sig.RetryAfter > 0 {
		return now.Add(*sig.RetryAfter), SourceRetryAfter, true
	}
	dur := sig.HeuristicDuration
	if dur <= 0 {
		dur = DefaultHeuristicDuration
	}
	return now.Add(dur), SourceHeuristic, true
}

// MemoryStore is a concurrency-safe in-memory Store for tests and single-run hosts.
type MemoryStore struct {
	mu      sync.RWMutex
	entries map[string]Entry
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{entries: make(map[string]Entry)}
}

func (m *MemoryStore) Get(_ context.Context, key string) (Entry, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.entries[key]
	return e, ok, nil
}

func (m *MemoryStore) Put(_ context.Context, key string, entry Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = entry
	return nil
}

func (m *MemoryStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, key)
	return nil
}
