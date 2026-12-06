package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

type HistoryAction string

const (
	CherryPickCommit HistoryAction = "cherry_pick"
	RevertCommit     HistoryAction = "revert"
)

// HistoryPlan applies one non-merge commit to a clean checked-out branch.
// It does not rewrite published history or silently resolve conflicts.
// A checkpoint is mandatory and must already preserve the approved HEAD.
type HistoryPlan struct {
	Directory    string
	Branch       string
	ExpectedHead string
	Target       string
	Action       HistoryAction
	CheckpointID string
}

type HistoryAdmission func(context.Context, HistoryPlan, func() error) error

// ApplyHistory requires host approval, repository exclusion and trusted
// hooks/configuration. Failed or conflicting operations are uncertain and
// must be reconciled; the SDK never runs an automatic abort or retry.
func (c Client) ApplyHistory(ctx context.Context, plan HistoryPlan, admit HistoryAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Directory) || !validOID(plan.ExpectedHead) ||
		!validOID(plan.Target) || !strings.HasPrefix(plan.Branch, "refs/heads/") ||
		!recoveryID.MatchString(plan.CheckpointID) ||
		(plan.Action != CherryPickCommit && plan.Action != RevertCommit) {
		return ErrInvalidPlan
	}
	return runAdmittedEffect(func(effect func() error) error {
		return admit(ctx, plan, effect)
	}, func() error {
		return c.applyHistory(ctx, plan)
	})
}

func (c Client) applyHistory(ctx context.Context, plan HistoryPlan) error {
	head, err := c.Head(ctx, plan.Directory)
	if err != nil {
		return err
	}
	branch, err := c.Branch(ctx, plan.Directory)
	if err != nil {
		return err
	}
	if head != plan.ExpectedHead || branch != plan.Branch {
		return ErrStalePlan
	}
	if err := c.ensureOrdinaryOperation(ctx, plan.Directory); err != nil {
		return err
	}
	changes, err := c.Status(ctx, plan.Directory)
	if err != nil {
		return err
	}
	if len(changes) != 0 {
		return ErrInvalidPlan
	}
	saved, err := c.Checkpoint(ctx, plan.Directory, plan.CheckpointID)
	if err != nil || saved != head {
		return ErrInvalidPlan
	}
	if err := c.requireCommit(ctx, plan.Directory, plan.Target); err != nil {
		return err
	}
	parents, err := c.read(ctx, plan.Directory, "--no-replace-objects", "rev-list", "--parents", "-n", "1", plan.Target, "--")
	if err != nil {
		return err
	}
	fields := strings.Fields(string(parents))
	if len(fields) != 2 || fields[0] != plan.Target {
		return ErrInvalidPlan
	}
	if plan.Action == RevertCommit {
		// Refuse to revert an unrelated commit that is not in current history.
		if _, err := c.read(ctx, plan.Directory, "--no-replace-objects", "merge-base", "--is-ancestor", plan.Target, head); err != nil {
			return ErrInvalidPlan
		}
	}
	if _, err := c.read(ctx, plan.Directory, stringGitHistoryAction(plan.Action), "--no-edit", plan.Target); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	actualBranch, err := c.Branch(ctx, plan.Directory)
	if err != nil || actualBranch != branch {
		return ErrUncertain
	}
	newHead, err := c.Head(ctx, plan.Directory)
	if err != nil || newHead == head {
		return ErrUncertain
	}
	newParents, err := c.read(ctx, plan.Directory, "--no-replace-objects", "rev-list", "--parents", "-n", "1", newHead, "--")
	if err != nil {
		return ErrUncertain
	}
	fields = strings.Fields(string(newParents))
	if len(fields) != 2 || fields[0] != newHead || fields[1] != head {
		return ErrUncertain
	}
	changes, err = c.Status(ctx, plan.Directory)
	if err != nil || len(changes) != 0 {
		return ErrUncertain
	}
	return c.ensureOrdinaryOperation(ctx, plan.Directory)
}

func stringGitHistoryAction(action HistoryAction) string {
	if action == CherryPickCommit {
		return "cherry-pick"
	}
	return "revert"
}
