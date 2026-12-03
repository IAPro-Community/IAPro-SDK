package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

type SyncAction string

const (
	FetchRemote SyncAction = "fetch"
	PushRemote  SyncAction = "push"
	FastForward SyncAction = "fast_forward"
)

var remoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// SyncPlan is an explicit, approved single-branch operation. Remote is a
// configured remote name, never a URL. FastForward uses an exact local OID;
// it does not fetch. No action uses force, prune, rebase or implicit pull.
type SyncPlan struct {
	Directory      string
	ExpectedBranch string
	ExpectedHead   string
	Action         SyncAction
	Remote         string
	RemoteBranch   string
	Target         string
}

// SyncAdmission must authorize actual configured fetch/push destinations
// (including URL rewrites, helpers, hooks and credentials), workspace identity,
// target, active users, approval and exclusion. No interactive prompt or
// arbitrary command is allowed by host process policy. Callback is synchronous.
type SyncAdmission func(context.Context, SyncPlan, func() error) error

func (c Client) ApplySync(ctx context.Context, plan SyncPlan, admit SyncAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Directory) || !validOID(plan.ExpectedHead) ||
		!strings.HasPrefix(plan.ExpectedBranch, "refs/heads/") {
		return ErrInvalidPlan
	}
	switch plan.Action {
	case FetchRemote, PushRemote:
		if !remoteName.MatchString(plan.Remote) || plan.RemoteBranch == "" ||
			strings.HasPrefix(plan.RemoteBranch, "-") || plan.Target != "" {
			return ErrInvalidPlan
		}
	case FastForward:
		if !validOID(plan.Target) || plan.Remote != "" || plan.RemoteBranch != "" {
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
		result = c.applySync(ctx, plan)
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

func (c Client) applySync(ctx context.Context, plan SyncPlan) error {
	branch, err := c.Branch(ctx, plan.Directory)
	if err != nil {
		return err
	}
	head, err := c.Head(ctx, plan.Directory)
	if err != nil {
		return err
	}
	if branch != plan.ExpectedBranch || head != plan.ExpectedHead {
		return ErrStalePlan
	}
	if err := c.ensureOrdinaryOperation(ctx, plan.Directory); err != nil {
		return err
	}
	if plan.Action != FetchRemote {
		changes, err := c.Status(ctx, plan.Directory)
		if err != nil {
			return err
		}
		if len(changes) != 0 {
			return ErrInvalidPlan
		}
	}
	var args []string
	if plan.Action == FastForward {
		kind, err := c.read(ctx, plan.Directory, "cat-file", "-t", plan.Target)
		if err != nil || strings.TrimSpace(string(kind)) != "commit" {
			return ErrInvalidPlan
		}
		if _, err := c.read(ctx, plan.Directory, "merge-base", "--is-ancestor", head, plan.Target); err != nil {
			return ErrInvalidPlan
		}
		args = []string{"merge", "--ff-only", "--no-edit", "--no-autostash", plan.Target}
	} else {
		out, err := c.read(ctx, plan.Directory, "remote")
		if err != nil {
			return err
		}
		found := false
		for _, name := range strings.Split(string(out), "\n") {
			if strings.TrimSuffix(name, "\r") == plan.Remote {
				found = true
				break
			}
		}
		if !found {
			return ErrInvalidPlan
		}
		remoteRef := "refs/heads/" + plan.RemoteBranch
		trackingRef := "refs/remotes/" + plan.Remote + "/" + plan.RemoteBranch
		for _, ref := range []string{remoteRef, trackingRef} {
			if _, err := c.read(ctx, plan.Directory, "check-ref-format", ref); err != nil {
				return ErrInvalidPlan
			}
		}
		if plan.Action == FetchRemote {
			args = []string{"-c", "fetch.prune=false", "-c", "fetch.pruneTags=false", "fetch",
				"--no-tags", "--no-prune", "--no-prune-tags", "--no-recurse-submodules", "--no-write-fetch-head",
				"--refmap=", "--", plan.Remote, remoteRef + ":" + trackingRef}
		} else {
			args = []string{"-c", "remote." + plan.Remote + ".mirror=false", "push",
				"--porcelain", "--no-force", "--no-follow-tags", "--no-recurse-submodules",
				"--", plan.Remote, head + ":" + remoteRef}
		}
	}
	// Remote authentication, network and checkout can exceed read timeouts.
	// A canceled or failed mutation is uncertain and never retried implicitly.
	if _, err := c.runBounded(ctx, plan.Directory, 60*time.Second, args...); err != nil {
		return errors.Join(ErrUncertain, ctx.Err())
	}
	current, err := c.Head(ctx, plan.Directory)
	if err != nil {
		return ErrUncertain
	}
	currentBranch, err := c.Branch(ctx, plan.Directory)
	if err != nil || currentBranch != branch {
		return ErrUncertain
	}
	expected := head
	if plan.Action == FastForward {
		expected = plan.Target
	}
	if current != expected {
		return ErrUncertain
	}
	return nil
}
