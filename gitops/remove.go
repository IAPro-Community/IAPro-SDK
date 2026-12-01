package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
)

// WorktreeRemovePlan removes a clean, integrated linked checkout only. The
// branch itself is retained. The host must ensure no agent or tool is using
// the checkout, and authorize the exact repository and integration commit.
type WorktreeRemovePlan struct {
	Source            string
	Target            string
	ExpectedHead      string
	IntegrationCommit string
}

type WorktreeRemoveAdmission func(context.Context, WorktreeRemovePlan, func() error) error

// RemoveWorktree never uses force or prune. Ignored files also block removal,
// because they can contain user data or generated artifacts worth preserving.
func (c Client) RemoveWorktree(ctx context.Context, plan WorktreeRemovePlan, admit WorktreeRemoveAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Source) || !filepath.IsAbs(plan.Target) ||
		!validOID(plan.ExpectedHead) || !validOID(plan.IntegrationCommit) {
		return ErrInvalidPlan
	}
	var entered atomic.Bool
	var result error
	err := admit(ctx, plan, func() error {
		if !entered.CompareAndSwap(false, true) {
			return ErrInvalidPlan
		}
		result = c.removeWorktree(ctx, plan)
		return result
	})
	if err != nil {
		return err
	}
	if !entered.Load() {
		return ErrInvalidPlan
	}
	return result
}

func (c Client) removeWorktree(ctx context.Context, plan WorktreeRemovePlan) error {
	source, err := filepath.EvalSymlinks(plan.Source)
	if err != nil {
		return ErrUnavailable
	}
	target, err := filepath.EvalSymlinks(plan.Target)
	if err != nil || source == target {
		return ErrInvalidPlan
	}
	trees, err := c.Worktrees(ctx, source)
	if err != nil {
		return err
	}
	found := false
	for i, wt := range trees {
		resolved, err := filepath.EvalSymlinks(wt.Path)
		if err != nil || resolved != target {
			continue
		}
		if i == 0 || wt.Bare || wt.Detached || wt.Locked || wt.Prunable {
			return ErrInvalidPlan
		}
		if wt.Head != plan.ExpectedHead {
			return ErrStalePlan
		}
		found = true
		break
	}
	if !found {
		return ErrInvalidPlan
	}
	if err := c.ensureOrdinaryOperation(ctx, target); err != nil {
		return err
	}
	status, err := c.read(ctx, target, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--ignored", "--untracked-files=all")
	if err != nil {
		return err
	}
	if len(status) != 0 {
		return ErrInvalidPlan
	}
	if _, err := c.read(ctx, source, "merge-base", "--is-ancestor", plan.ExpectedHead, plan.IntegrationCommit); err != nil {
		return ErrInvalidPlan
	}
	current, err := c.Head(ctx, target)
	if err != nil || current != plan.ExpectedHead {
		return ErrStalePlan
	}
	if _, err := c.read(ctx, source, "worktree", "remove", "--", target); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return nil
}
