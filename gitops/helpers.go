package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// RevParse runs a read-only `git rev-parse` through the hardened client and
// returns the trimmed output. Callers must not pass untrusted option flags
// beginning with '-' unless intended as rev-parse arguments.
func (c Client) RevParse(ctx context.Context, dir string, args ...string) (string, error) {
	if len(args) == 0 {
		return "", ErrInvalidPlan
	}
	cmdArgs := make([]string, 0, len(args)+1)
	cmdArgs = append(cmdArgs, "rev-parse")
	cmdArgs = append(cmdArgs, args...)
	out, err := c.read(ctx, dir, cmdArgs...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// MergeBase returns the common ancestor commit OID of refs a and b using
// --no-replace-objects and hardened Git configuration.
func (c Client) MergeBase(ctx context.Context, dir, a, b string) (string, error) {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" || strings.HasPrefix(a, "-") || strings.HasPrefix(b, "-") {
		return "", ErrInvalidPlan
	}
	out, err := c.read(ctx, dir, "--no-replace-objects", "merge-base", a, b)
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !validOID(oid) {
		return "", ErrUnavailable
	}
	return oid, nil
}

// DiffNames executes `git diff --name-only -z` through the hardened client and
// returns the changed paths without NUL framing ambiguity.
func (c Client) DiffNames(ctx context.Context, dir string, args ...string) ([]string, error) {
	cmdArgs := make([]string, 0, len(args)+6)
	cmdArgs = append(cmdArgs, "--no-optional-locks", "diff", "--no-ext-diff", "--no-textconv", "--name-only", "-z")
	cmdArgs = append(cmdArgs, args...)
	out, err := c.read(ctx, dir, cmdArgs...)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []string{}, nil
	}
	raw := strings.TrimSuffix(string(out), "\x00")
	if raw == "" {
		return []string{}, nil
	}
	return strings.Split(raw, "\x00"), nil
}

// ShowFile reads a single Git object specification via `git show`, bounded by
// maxOutput and executed with hardenedGitArgs.
func (c Client) ShowFile(ctx context.Context, dir, spec string) ([]byte, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || strings.HasPrefix(spec, "-") || strings.ContainsAny(spec, "\x00\r\n") {
		return nil, ErrInvalidPlan
	}
	return c.read(ctx, dir, "--no-optional-locks", "show", spec)
}

// WorktreeAddDetached creates a detached linked worktree at plan.Destination
// pointing at the exact commit plan.Base. The host owns authorization and
// serialization via admit.
func (c Client) WorktreeAddDetached(ctx context.Context, plan WorktreeCreatePlan, admit WorktreeAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Source) || !filepath.IsAbs(plan.Destination) ||
		filepath.Clean(plan.Source) == filepath.Clean(plan.Destination) ||
		!validOID(plan.Base) {
		return ErrInvalidPlan
	}
	return runAdmittedEffect(func(effect func() error) error {
		return admit(ctx, plan, effect)
	}, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.requireCommit(ctx, plan.Source, plan.Base); err != nil {
			return err
		}
		if err := c.checkoutMutation(ctx, plan.Source, "worktree", "add", "--detach", "--", plan.Destination, plan.Base); err != nil {
			return errors.Join(ErrUncertain, err)
		}
		return nil
	})
}

// WorktreeRemoveForce removes a registered linked worktree even when it has
// uncommitted or unmerged changes. It is strictly gated by admission and
// refuses the main repository checkout, bare checkouts, or unregistered paths.
func (c Client) WorktreeRemoveForce(ctx context.Context, plan WorktreeRemovePlan, admit WorktreeRemoveAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Source) || !filepath.IsAbs(plan.Target) {
		return ErrInvalidPlan
	}
	return runAdmittedEffect(func(effect func() error) error {
		return admit(ctx, plan, effect)
	}, func() error {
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
			if i == 0 || wt.Bare {
				return ErrInvalidPlan
			}
			found = true
			break
		}
		if !found {
			return ErrInvalidPlan
		}
		if err := c.checkoutMutation(ctx, source, "worktree", "remove", "--force", "--", target); err != nil {
			return errors.Join(ErrUncertain, err)
		}
		return nil
	})
}

// WorktreePrune removes stale worktree administrative metadata through the
// hardened Git client.
func (c Client) WorktreePrune(ctx context.Context, dir string) error {
	return c.checkoutMutation(ctx, dir, "worktree", "prune")
}
