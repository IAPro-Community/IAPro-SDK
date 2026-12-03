package gitops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
)

var (
	ErrInvalidPlan = errors.New("invalid git operation plan")
	ErrStalePlan   = errors.New("git operation plan is stale")
	ErrUncertain   = errors.New("git operation outcome uncertain; reconcile before retry")
)

// StagedPreview is an immutable observation of the staged patch, not a
// permission to send it to a model or to commit. Patch is sensitive.
type StagedPreview struct {
	Head        string `json:"head"`
	Fingerprint string `json:"fingerprint"`
	Patch       string `json:"patch"`
}

func validOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

func (c Client) Head(ctx context.Context, dir string) (string, error) {
	out, err := c.read(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !validOID(oid) {
		return "", ErrUnavailable
	}
	return oid, nil
}

// PreviewStaged reads the index relative to an explicit observed HEAD. It
// fails on an unborn branch, unresolved conflicts or a changed HEAD. The host
// must use its own workspace lease and revalidate before any subsequent write.
// The fingerprint is an observation, not a filesystem lock.
func (c Client) PreviewStaged(ctx context.Context, dir string) (StagedPreview, error) {
	head, err := c.Head(ctx, dir)
	if err != nil {
		return StagedPreview{}, err
	}
	unmerged, err := c.read(ctx, dir, "ls-files", "--unmerged", "-z")
	if err != nil {
		return StagedPreview{}, err
	}
	if len(unmerged) != 0 {
		return StagedPreview{}, ErrInvalidPlan
	}
	index, err := c.read(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return StagedPreview{}, err
	}
	patch, err := c.read(ctx, dir, "--no-optional-locks", "diff", "--cached", "--no-color", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", "--binary", head, "--")
	if err != nil {
		return StagedPreview{}, err
	}
	current, err := c.Head(ctx, dir)
	if err != nil {
		return StagedPreview{}, err
	}
	after, err := c.read(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return StagedPreview{}, err
	}
	if current != head || !bytes.Equal(index, after) {
		return StagedPreview{}, ErrStalePlan
	}
	h := sha256.New()
	_, _ = h.Write([]byte(head + "\x00"))
	_, _ = h.Write(index)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(patch)
	return StagedPreview{Head: head, Fingerprint: hex.EncodeToString(h.Sum(nil)), Patch: string(patch)}, nil
}

// WorktreeCreatePlan binds a new branch and destination to an exact base
// commit. Source is the existing, host-authorized repository checkout.
type WorktreeCreatePlan struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Branch      string `json:"branch"`
	Base        string `json:"base"`
}

// WorktreeAdmission must authorize both paths, repository identity, branch,
// trusted repository configuration (checkout can execute hooks/filters), and
// serialize competing writers for the duration of effect. Never implement it
// with an unconditional allow or expose this method directly to a remote client.
type WorktreeAdmission func(context.Context, WorktreeCreatePlan, func() error) error

// CreateWorktree creates a new branch only; it never overwrites an existing
// branch or removes a checkout. The host owns authorization and reconciliation.
// A failing mutation may have partial effects; do not automatically retry.
func (c Client) CreateWorktree(ctx context.Context, plan WorktreeCreatePlan, admit WorktreeAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Source) || !filepath.IsAbs(plan.Destination) ||
		filepath.Clean(plan.Source) == filepath.Clean(plan.Destination) ||
		!validOID(plan.Base) || plan.Branch == "" || strings.HasPrefix(plan.Branch, "-") ||
		strings.ContainsAny(plan.Branch, "\x00\r\n") {
		return ErrInvalidPlan
	}
	var entered atomic.Bool
	var result error
	err := admit(ctx, plan, func() error {
		if !entered.CompareAndSwap(false, true) {
			return ErrInvalidPlan
		}
		result = c.createWorktree(ctx, plan)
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

func (c Client) createWorktree(ctx context.Context, plan WorktreeCreatePlan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := c.read(ctx, plan.Source, "check-ref-format", "refs/heads/"+plan.Branch); err != nil {
		return ErrInvalidPlan
	}
	kind, err := c.read(ctx, plan.Source, "cat-file", "-t", plan.Base)
	if err != nil || strings.TrimSpace(string(kind)) != "commit" {
		return ErrInvalidPlan
	}
	if _, err := c.read(ctx, plan.Source, "worktree", "add", "-b", plan.Branch, "--", plan.Destination, plan.Base); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return nil
}
