package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

var recoveryID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)

// CheckpointPlan creates a new immutable recovery reference for a committed
// state. It does not save the index, untracked files or working-tree changes.
// The host authorizes repository identity, checkpoint ID and writer exclusion.
type CheckpointPlan struct {
	Directory string
	Branch    string
	Head      string
	ID        string
}

type CheckpointAdmission func(context.Context, CheckpointPlan, func() error) error

func checkpointRef(id string) (string, error) {
	if !recoveryID.MatchString(id) {
		return "", ErrInvalidPlan
	}
	return "refs/iapro/recovery/" + id, nil
}

// CreateCheckpoint preserves HEAD under a dedicated reference without
// moving HEAD or modifying the index/working tree. The compare-and-swap
// against the zero OID prevents overwriting an existing checkpoint.
func (c Client) CreateCheckpoint(ctx context.Context, plan CheckpointPlan, admit CheckpointAdmission) error {
	ref, err := checkpointRef(plan.ID)
	if err != nil || admit == nil || !filepath.IsAbs(plan.Directory) || !validOID(plan.Head) ||
		!strings.HasPrefix(plan.Branch, "refs/heads/") {
		return ErrInvalidPlan
	}
	return runAdmittedEffect(func(effect func() error) error {
		return admit(ctx, plan, effect)
	}, func() error {
		head, err := c.Head(ctx, plan.Directory)
		if err != nil {
			return err
		}
		branch, err := c.Branch(ctx, plan.Directory)
		if err != nil {
			return err
		}
		if head != plan.Head || branch != plan.Branch {
			return ErrStalePlan
		}
		if err := c.requireCommit(ctx, plan.Directory, plan.Head); err != nil {
			return err
		}
		if _, err := c.read(ctx, plan.Directory, "update-ref", ref, plan.Head, strings.Repeat("0", len(plan.Head))); err != nil {
			return errors.Join(ErrUncertain, err)
		}
		actual, err := c.Checkpoint(ctx, plan.Directory, plan.ID)
		if err != nil || actual != plan.Head {
			return ErrUncertain
		}
		return nil
	})
}

// Checkpoint resolves an authorized recovery reference. To recover, the host
// can use ApplyBranch(CreateBranch) or CreateWorktree with the returned exact
// commit. No reset, force-update, stash pop or destructive rollback is used.
func (c Client) Checkpoint(ctx context.Context, dir, id string) (string, error) {
	ref, err := checkpointRef(id)
	if err != nil {
		return "", err
	}
	out, err := c.read(ctx, dir, "show-ref", "--verify", "--hash", ref)
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if err := c.requireCommit(ctx, dir, oid); err != nil {
		return "", err
	}
	return oid, nil
}
