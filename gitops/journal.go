package gitops

import (
	"context"
	"errors"
	"time"
)

var ErrJournalExists = errors.New("git operation already recorded; reconcile instead of retrying")

type JournalState string

const (
	JournalPending   JournalState = "pending"
	JournalSucceeded JournalState = "succeeded"
	JournalUncertain JournalState = "uncertain"
)

// JournalRecord contains only opaque host IDs and hashes, never source,
// command output, credentials, remote URLs or commit messages.
type JournalRecord struct {
	ID          string       `json:"id"`
	Repository  string       `json:"repository"`
	PlanDigest  string       `json:"plan_digest"`
	BeforeHead  string       `json:"before_head"`
	State       JournalState `json:"state"`
	StartedAt   time.Time    `json:"started_at"`
	CompletedAt time.Time    `json:"completed_at,omitempty"`
}

// JournalStore is a host persistence port. Begin must atomically and durably
// insert only if ID is absent. Finish must atomically transition exactly the
// matching pending record to its terminal outcome. Never delete an ID to retry.
// Pending after a process crash means reconcile, not permission to repeat.
type JournalStore interface {
	Begin(context.Context, JournalRecord) (bool, error)
	Finish(context.Context, JournalRecord, JournalRecord) (bool, error)
}

// RunJournaled records intent before invoking an already authorized typed Git
// operation. The host holds its repository lease across intent, effect and
// outcome persistence and supplies a digest of the exact approved plan.
// Errors (including cancellation) conservatively become uncertain. The SDK
// does not infer rollback safety or replay an operation from a journal record.
func RunJournaled(ctx context.Context, store JournalStore, record JournalRecord, now func() time.Time, effect func() error) error {
	if store == nil || now == nil || effect == nil ||
		!recoveryID.MatchString(record.ID) || !validFingerprint(record.Repository) ||
		!validFingerprint(record.PlanDigest) || !validOID(record.BeforeHead) ||
		record.State != "" || !record.StartedAt.IsZero() || !record.CompletedAt.IsZero() {
		return ErrInvalidPlan
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	record.State = JournalPending
	record.StartedAt = now().UTC()
	if record.StartedAt.IsZero() {
		return ErrInvalidPlan
	}
	inserted, err := store.Begin(ctx, record)
	if err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	if !inserted {
		return ErrJournalExists
	}
	effectErr := ctx.Err()
	if effectErr == nil {
		effectErr = effect()
	}
	outcome := record
	outcome.State = JournalSucceeded
	if effectErr != nil {
		outcome.State = JournalUncertain
	}
	outcome.CompletedAt = now().UTC()
	if outcome.CompletedAt.Before(record.StartedAt) {
		outcome.CompletedAt = record.StartedAt
	}
	// Persist outcome even if the caller canceled after an external effect.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	finished, err := store.Finish(finishCtx, record, outcome)
	if err != nil || !finished {
		return errors.Join(ErrUncertain, effectErr, err)
	}
	if effectErr != nil {
		return errors.Join(ErrUncertain, effectErr)
	}
	return nil
}
