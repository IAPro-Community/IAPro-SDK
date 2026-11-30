// Package conformance defines the shared vocabulary for one provider attempt
// and the single chain-advance rule hosts must use. It does not parse provider
// output and does not own quota, credentials or persistence: it only names the
// evidence and delegates the decision to routing.CanAdvanceChain.
package conformance

import (
	"fmt"

	"github.com/IAPro-Community/IAPro-SDK/routing"
)

// Outcome is the finisher state of one attempt.
type Outcome string

const (
	// OutcomeSucceeded means the attempt finished with a usable answer.
	OutcomeSucceeded Outcome = "succeeded"
	// OutcomeFailedBeforeOutput means it failed before any text reached the host.
	OutcomeFailedBeforeOutput Outcome = "failed_before_output"
	// OutcomeFailedAfterOutput means it failed after text was streamed.
	OutcomeFailedAfterOutput Outcome = "failed_after_output"
	// OutcomeCanceled means the caller canceled the attempt.
	OutcomeCanceled Outcome = "canceled"
	// OutcomeAuthFailed means the credential was rejected; it is never transient.
	OutcomeAuthFailed Outcome = "auth_failed"
	// OutcomeUnavailable means a transient provider failure (network, 429, 5xx).
	OutcomeUnavailable Outcome = "unavailable"
)

// Evidence is what a host records about one attempt. The zero value is an
// unclassified attempt and never authorizes a retry.
type Evidence struct {
	Outcome Outcome
	// Chunks is how many text chunks the adapter delivered.
	Chunks int
	// BeforeDispatch marks a failure proven to happen before any request or
	// process was started.
	BeforeDispatch bool
	// EffectsPossible marks an adapter that may have executed external effects
	// (native commands, tools) before failing.
	EffectsPossible bool
	// Canceled marks a caller cancellation, independent of Outcome.
	Canceled bool
	// EffectsReconciled and NoSideEffects report verified absence of effects
	// after reconciliation. They only matter together.
	EffectsReconciled bool
	NoSideEffects     bool
}

// Boundary maps the evidence to the SDK chain boundary. The configured account
// chain is the host's authorization, so Authorized is always true here; a host
// that has not authorized the chain must not call this package at all.
func (e Evidence) Boundary() routing.ChainBoundary {
	return routing.ChainBoundary{
		Authorized:        true,
		Retryable:         e.Outcome == OutcomeUnavailable || e.Outcome == OutcomeFailedBeforeOutput,
		Canceled:          e.Canceled || e.Outcome == OutcomeCanceled,
		OutputEmitted:     e.Chunks > 0,
		BeforeDispatch:    e.BeforeDispatch,
		EffectsPossible:   e.EffectsPossible,
		EffectsReconciled: e.EffectsReconciled,
		NoSideEffects:     e.NoSideEffects,
	}
}

// FallbackAllowed reports whether the host may advance to the next account.
// The rule is not reimplemented here: routing is the authority.
func (e Evidence) FallbackAllowed() bool { return routing.CanAdvanceChain(e.Boundary()) }

// Validate reports a malformed evidence value. Hosts call it before asserting
// the outcome, so a typo cannot silently pass a conformance test.
func (e Evidence) Validate() error {
	switch e.Outcome {
	case OutcomeSucceeded, OutcomeFailedBeforeOutput, OutcomeFailedAfterOutput,
		OutcomeCanceled, OutcomeAuthFailed, OutcomeUnavailable:
	default:
		return fmt.Errorf("conformance: unknown outcome %q", e.Outcome)
	}
	if e.Chunks < 0 {
		return fmt.Errorf("conformance: negative chunk count %d", e.Chunks)
	}
	return nil
}

// Expectation is what an adapter's conformance test asserts about one attempt.
type Expectation struct {
	Outcome  Outcome
	Fallback bool
}

// Check validates the evidence and compares it with the expectation. Adapters
// wrap the returned error in their own test framework.
func (e Evidence) Check(want Expectation) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if e.Outcome != want.Outcome {
		return fmt.Errorf("conformance: outcome = %q, want %q", e.Outcome, want.Outcome)
	}
	if got := e.FallbackAllowed(); got != want.Fallback {
		return fmt.Errorf("conformance: fallback = %v, want %v for outcome %q", got, want.Fallback, e.Outcome)
	}
	return nil
}
