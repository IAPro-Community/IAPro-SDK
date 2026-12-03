package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
)

type BranchAction string

const (
	CreateBranch BranchAction = "create"
	SwitchBranch BranchAction = "switch"
	AttachBranch BranchAction = "attach_worktree"
)

// BranchPlan binds a branch action to both the current checkout and exact
// destination commit. Creation does not switch HEAD; attachment does not
// create a branch. No action guesses a remote or rewrites an existing ref.
type BranchPlan struct {
	Directory      string
	ExpectedBranch string
	ExpectedHead   string
	Action         BranchAction
	Name           string
	Target         string
	Destination    string
}

// BranchAdmission must authorize repository identity, paths, active agent
// exclusion, target policy and trusted Git configuration for the full effect.
// It is a synchronous host callback, not an authorization bypass.
type BranchAdmission func(context.Context, BranchPlan, func() error) error

func (c Client) ApplyBranch(ctx context.Context, plan BranchPlan, admit BranchAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Directory) || !validOID(plan.ExpectedHead) ||
		!validOID(plan.Target) || !strings.HasPrefix(plan.ExpectedBranch, "refs/heads/") ||
		plan.Name == "" || strings.HasPrefix(plan.Name, "-") ||
		strings.ContainsAny(plan.Name, "\x00\r\n") {
		return ErrInvalidPlan
	}
	switch plan.Action {
	case CreateBranch, SwitchBranch:
		if plan.Destination != "" {
			return ErrInvalidPlan
		}
	case AttachBranch:
		if !filepath.IsAbs(plan.Destination) || filepath.Clean(plan.Destination) == filepath.Clean(plan.Directory) {
			return ErrInvalidPlan
		}
	default:
		return ErrInvalidPlan
	}
	var entered atomic.Bool
	var result error
	err := admit(ctx, plan, func() error {
		if !entered.CompareAndSwap(false, true) {
			return ErrInvalidPlan
		}
		result = c.applyBranch(ctx, plan)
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

func (c Client) applyBranch(ctx context.Context, plan BranchPlan) error {
	head, err := c.Head(ctx, plan.Directory)
	if err != nil {
		return err
	}
	ref, err := c.Branch(ctx, plan.Directory)
	if err != nil {
		return err
	}
	if head != plan.ExpectedHead || ref != plan.ExpectedBranch {
		return ErrStalePlan
	}
	if err := c.ensureOrdinaryOperation(ctx, plan.Directory); err != nil {
		return err
	}
	targetRef := "refs/heads/" + plan.Name
	if _, err := c.read(ctx, plan.Directory, "check-ref-format", targetRef); err != nil {
		return ErrInvalidPlan
	}
	kind, err := c.read(ctx, plan.Directory, "cat-file", "-t", plan.Target)
	if err != nil || strings.TrimSpace(string(kind)) != "commit" {
		return ErrInvalidPlan
	}
	if plan.Action != CreateBranch {
		target, err := c.read(ctx, plan.Directory, "rev-parse", "--verify", targetRef)
		if err != nil || strings.TrimSpace(string(target)) != plan.Target {
			return ErrStalePlan
		}
		trees, err := c.Worktrees(ctx, plan.Directory)
		if err != nil {
			return err
		}
		for _, tree := range trees {
			if tree.Branch == plan.Name {
				return ErrInvalidPlan
			}
		}
	}
	var args []string
	checkout := plan.Directory
	expectedBranch, expectedHead := ref, head
	switch plan.Action {
	case CreateBranch:
		args = []string{"branch", "--", plan.Name, plan.Target}
	case SwitchBranch:
		changes, err := c.Status(ctx, plan.Directory)
		if err != nil {
			return err
		}
		if len(changes) != 0 {
			return ErrInvalidPlan
		}
		args = []string{"switch", "--no-guess", "--", plan.Name}
		expectedBranch, expectedHead = targetRef, plan.Target
	case AttachBranch:
		args = []string{"worktree", "add", "--", plan.Destination, plan.Name}
		checkout = plan.Destination
		expectedBranch, expectedHead = targetRef, plan.Target
	}
	if _, err := c.read(ctx, plan.Directory, args...); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	actualHead, err := c.Head(ctx, checkout)
	if err != nil || actualHead != expectedHead {
		return ErrUncertain
	}
	actualBranch, err := c.Branch(ctx, checkout)
	if err != nil || actualBranch != expectedBranch {
		return ErrUncertain
	}
	target, err := c.read(ctx, plan.Directory, "rev-parse", "--verify", targetRef)
	if err != nil || strings.TrimSpace(string(target)) != plan.Target {
		return ErrUncertain
	}
	return nil
}
