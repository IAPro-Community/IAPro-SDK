package gitops

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
)

type IndexAction string

const (
	Stage   IndexAction = "stage"
	Unstage IndexAction = "unstage"
	Commit  IndexAction = "commit"
)

// IndexPlan describes an explicitly approved operation on an existing branch.
// Stage selects paths, not file contents: the host must prevent concurrent
// edits and show the staged result before a separate commit is authorized.
type IndexPlan struct {
	Directory           string
	Branch              string
	ExpectedHead        string
	ExpectedFingerprint string
	Action              IndexAction
	Paths               []string
	Message             string
}

// IndexAdmission owns repository identity, policy, the user approval and
// workspace exclusion for the complete operation. The callback is synchronous
// and single-use. Git hooks and filters are trusted only by host policy.
type IndexAdmission func(context.Context, IndexPlan, func() error) error

func validPath(p string) bool {
	if p == "" || p == "." || p == ".." || strings.ContainsRune(p, 0) ||
		path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" ||
		strings.HasPrefix(p, "../") || path.Clean(p) != p {
		return false
	}
	return filepath.Separator != '\\' || !strings.ContainsRune(p, '\\')
}

func validFingerprint(s string) bool {
	return len(s) == 64 && validOID(s)
}

func (c Client) Branch(ctx context.Context, dir string) (string, error) {
	out, err := c.read(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return "", err
	}
	ref := strings.TrimSpace(string(out))
	if !strings.HasPrefix(ref, "refs/heads/") || len(ref) == len("refs/heads/") {
		return "", ErrUnavailable
	}
	return ref, nil
}

// ensureOrdinaryOperation refuses commits/staging during sequencer or merge
// operations. Specialized workflows need separate, explicitly approved plans.
func (c Client) ensureOrdinaryOperation(ctx context.Context, dir string) error {
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
		out, err := c.read(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", name)
		if err != nil {
			return err
		}
		p := strings.TrimSuffix(string(out), "\n")
		p = strings.TrimSuffix(p, "\r")
		if !filepath.IsAbs(p) {
			return ErrUnavailable
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return ErrInvalidPlan
		}
	}
	return nil
}

// ApplyIndex performs exactly one requested action, after fresh observation
// and host admission. It never pushes, skips hooks, rewrites history or retries.
func (c Client) ApplyIndex(ctx context.Context, plan IndexPlan, admit IndexAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Directory) || !strings.HasPrefix(plan.Branch, "refs/heads/") ||
		!validOID(plan.ExpectedHead) || !validFingerprint(plan.ExpectedFingerprint) {
		return ErrInvalidPlan
	}
	plan.Paths = append([]string(nil), plan.Paths...)
	switch plan.Action {
	case Stage, Unstage:
		if len(plan.Paths) == 0 || len(plan.Paths) > 256 || plan.Message != "" {
			return ErrInvalidPlan
		}
		for _, p := range plan.Paths {
			if !validPath(p) {
				return ErrInvalidPlan
			}
		}
	case Commit:
		if len(plan.Paths) != 0 || strings.TrimSpace(plan.Message) == "" ||
			len(plan.Message) > 16<<10 || strings.ContainsRune(plan.Message, 0) {
			return ErrInvalidPlan
		}
	default:
		return ErrInvalidPlan
	}
	// Keep the effect's paths independent of the admission implementation.
	approved := plan
	approved.Paths = append([]string(nil), plan.Paths...)
	var entered atomic.Bool
	var result error
	err := admit(ctx, approved, func() error {
		if !entered.CompareAndSwap(false, true) {
			return ErrInvalidPlan
		}
		result = c.applyIndex(ctx, plan)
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

func (c Client) applyIndex(ctx context.Context, plan IndexPlan) error {
	ref, err := c.Branch(ctx, plan.Directory)
	if err != nil {
		return err
	}
	if ref != plan.Branch {
		return ErrStalePlan
	}
	if err := c.ensureOrdinaryOperation(ctx, plan.Directory); err != nil {
		return err
	}
	preview, err := c.PreviewStaged(ctx, plan.Directory)
	if err != nil {
		return err
	}
	if preview.Head != plan.ExpectedHead || preview.Fingerprint != plan.ExpectedFingerprint {
		return ErrStalePlan
	}
	// Validate paths against the observed status, so a directory or glob cannot
	// be used to implicitly select unrelated changes.
	if plan.Action != Commit {
		changes, err := c.Status(ctx, plan.Directory)
		if err != nil {
			return err
		}
		allowed := make(map[string]bool)
		for _, change := range changes {
			if plan.Action == Unstage && (change.Index == " " || change.Index == "?" || change.Index == "!") {
				continue
			}
			allowed[change.Path] = true
			if change.OriginalPath != "" {
				allowed[change.OriginalPath] = true
			}
		}
		for _, p := range plan.Paths {
			if !allowed[p] {
				return ErrInvalidPlan
			}
		}
		args := []string{"--literal-pathspecs", "add", "-A", "--"}
		if plan.Action == Unstage {
			args = []string{"--literal-pathspecs", "restore", "--staged", "--source=" + preview.Head, "--"}
		}
		if _, err := c.read(ctx, plan.Directory, append(args, plan.Paths...)...); err != nil {
			return errors.Join(ErrUncertain, err)
		}
		return nil
	}
	if preview.Patch == "" {
		return ErrInvalidPlan
	}
	tree, err := c.read(ctx, plan.Directory, "write-tree")
	if err != nil || !validOID(strings.TrimSpace(string(tree))) {
		return ErrUnavailable
	}
	// Normal Git commit honors hooks and signing. Verify the resulting tree
	// and parent: a hook that changes the index is not silently accepted.
	if _, err := c.read(ctx, plan.Directory, "commit", "-m", plan.Message); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	parents, err := c.read(ctx, plan.Directory, "rev-list", "--parents", "-n", "1", "HEAD")
	if err != nil {
		return errors.Join(ErrUncertain, err)
	}
	fields := strings.Fields(string(parents))
	if len(fields) != 2 || fields[1] != preview.Head {
		return ErrUncertain
	}
	actualTree, err := c.read(ctx, plan.Directory, "rev-parse", "HEAD^{tree}")
	if err != nil || strings.TrimSpace(string(actualTree)) != strings.TrimSpace(string(tree)) {
		return ErrUncertain
	}
	actualRef, err := c.Branch(ctx, plan.Directory)
	if err != nil || actualRef != plan.Branch {
		return ErrUncertain
	}
	return nil
}
