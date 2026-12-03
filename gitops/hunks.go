package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type Hunk struct {
	ID    string `json:"id"`
	Patch string `json:"patch"`
}

type HunkReview struct {
	Head        string    `json:"head"`
	Branch      string    `json:"branch"`
	Fingerprint string    `json:"fingerprint"`
	Path        string    `json:"path"`
	Scope       DiffScope `json:"scope"`
	Hunks       []Hunk    `json:"hunks"`
}

type HunkPlan struct {
	Directory   string
	Path        string
	Scope       DiffScope
	Head        string
	Branch      string
	Fingerprint string
	HunkIDs     []string
}

type HunkAdmission func(context.Context, HunkPlan, func() error) error

var regularIndexHeader = regexp.MustCompile(`^index [0-9a-f]+\.\.[0-9a-f]+ 100(644|755)$`)
var hunkHeader = regexp.MustCompile(`^@@ -[0-9]+(,[0-9]+)? \+[0-9]+(,[0-9]+)? @@`)

// splitHunks accepts only ordinary single-file text modifications with
// unchanged regular-file mode. Binary, rename, addition, deletion, submodule
// and mode-changing patches are deliberately handled by whole-file staging.
func splitHunks(patch string) (string, []string, error) {
	if patch == "" || !utf8.ValidString(patch) || strings.ContainsRune(patch, 0) || !strings.HasSuffix(patch, "\n") {
		return "", nil, ErrInvalidPlan
	}
	lines := strings.SplitAfter(patch, "\n")
	if len(lines) < 7 || !strings.HasPrefix(lines[0], "diff --git ") ||
		!regularIndexHeader.MatchString(strings.TrimSuffix(lines[1], "\n")) ||
		!strings.HasPrefix(lines[2], "--- ") || !strings.HasPrefix(lines[3], "+++ ") {
		return "", nil, ErrInvalidPlan
	}
	// Omit the full-file target blob ID: only selected hunks will be applied.
	header := lines[0] + lines[2] + lines[3]
	hunks := make([]string, 0)
	var current strings.Builder
	for _, line := range lines[4:] {
		if line == "" {
			continue
		}
		if hunkHeader.MatchString(line) {
			if current.Len() != 0 {
				hunks = append(hunks, current.String())
				current.Reset()
			}
		} else if current.Len() == 0 || !strings.ContainsRune(" +-\\", rune(line[0])) {
			return "", nil, ErrInvalidPlan
		}
		current.WriteString(line)
	}
	if current.Len() != 0 {
		hunks = append(hunks, current.String())
	}
	if len(hunks) == 0 || len(hunks) > 1024 {
		return "", nil, ErrInvalidPlan
	}
	return header, hunks, nil
}

func (c Client) hunkPatch(ctx context.Context, dir, path string, scope DiffScope) (string, error) {
	args := []string{"--no-optional-locks", "--literal-pathspecs", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-relative", "--src-prefix=a/", "--dst-prefix=b/", "--unified=3", "--ignore-submodules=none"}
	switch scope {
	case DiffStaged:
		args = append(args, "--cached")
	case DiffUnstaged:
	default:
		return "", ErrInvalidPlan
	}
	out, err := c.read(ctx, dir, append(args, "--", path)...)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// ReviewHunks binds a single tracked text file's hunks to branch, HEAD,
// staged index and the full scoped patch. The host holds its workspace lease
// for coherent observations; no source is sent to any provider.
func (c Client) ReviewHunks(ctx context.Context, dir, path string, scope DiffScope) (HunkReview, error) {
	review, _, err := c.reviewHunks(ctx, dir, path, scope)
	return review, err
}

func (c Client) reviewHunks(ctx context.Context, dir, path string, scope DiffScope) (HunkReview, string, error) {
	if !validPath(path) || (scope != DiffStaged && scope != DiffUnstaged) {
		return HunkReview{}, "", ErrInvalidPlan
	}
	repo, err := c.Repository(ctx, dir)
	if err != nil {
		return HunkReview{}, "", err
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil || filepath.Clean(root) != repo.Root {
		return HunkReview{}, "", ErrInvalidPlan
	}
	branch, err := c.Branch(ctx, dir)
	if err != nil {
		return HunkReview{}, "", err
	}
	before, err := c.PreviewStaged(ctx, dir)
	if err != nil {
		return HunkReview{}, "", err
	}
	changes, err := c.Status(ctx, dir)
	if err != nil {
		return HunkReview{}, "", err
	}
	eligible := false
	for _, change := range changes {
		if change.Path == path && change.OriginalPath == "" {
			eligible = (scope == DiffStaged && change.Index == "M") || (scope == DiffUnstaged && change.Worktree == "M")
		}
	}
	if !eligible {
		return HunkReview{}, "", ErrInvalidPlan
	}
	patch, err := c.hunkPatch(ctx, dir, path, scope)
	if err != nil {
		return HunkReview{}, "", err
	}
	header, chunks, err := splitHunks(patch)
	if err != nil {
		return HunkReview{}, "", err
	}
	after, err := c.PreviewStaged(ctx, dir)
	if err != nil {
		return HunkReview{}, "", err
	}
	currentBranch, err := c.Branch(ctx, dir)
	if err != nil {
		return HunkReview{}, "", err
	}
	currentPatch, err := c.hunkPatch(ctx, dir, path, scope)
	if err != nil {
		return HunkReview{}, "", err
	}
	if branch != currentBranch || before.Fingerprint != after.Fingerprint || patch != currentPatch {
		return HunkReview{}, "", ErrStalePlan
	}
	sum := sha256.Sum256([]byte(branch + "\x00" + after.Fingerprint + "\x00" + path + "\x00" + string(scope) + "\x00" + patch))
	r := HunkReview{Head: after.Head, Branch: branch, Fingerprint: hex.EncodeToString(sum[:]), Path: path, Scope: scope, Hunks: make([]Hunk, 0, len(chunks))}
	for _, chunk := range chunks {
		id := sha256.Sum256([]byte(r.Fingerprint + "\x00" + chunk))
		r.Hunks = append(r.Hunks, Hunk{ID: hex.EncodeToString(id[:]), Patch: chunk})
	}
	return r, header, nil
}

// ApplyHunks accepts only IDs issued by ReviewHunks, never arbitrary patches.
// It regenerates the patch under admission and applies selected hunks to the
// index only; staged scope reverses them. The working file is not modified.
func (c Client) ApplyHunks(ctx context.Context, plan HunkPlan, admit HunkAdmission) error {
	if admit == nil || !filepath.IsAbs(plan.Directory) || !validPath(plan.Path) ||
		!validOID(plan.Head) || !validFingerprint(plan.Fingerprint) ||
		!strings.HasPrefix(plan.Branch, "refs/heads/") ||
		(plan.Scope != DiffStaged && plan.Scope != DiffUnstaged) || len(plan.HunkIDs) == 0 || len(plan.HunkIDs) > 1024 {
		return ErrInvalidPlan
	}
	plan.HunkIDs = append([]string(nil), plan.HunkIDs...)
	sort.Strings(plan.HunkIDs)
	for i, id := range plan.HunkIDs {
		if !validFingerprint(id) || (i > 0 && plan.HunkIDs[i-1] == id) {
			return ErrInvalidPlan
		}
	}
	approved := plan
	approved.HunkIDs = append([]string(nil), plan.HunkIDs...)
	return runAdmittedEffect(func(effect func() error) error {
		return admit(ctx, approved, effect)
	}, func() error {
		if err := c.ensureOrdinaryOperation(ctx, plan.Directory); err != nil {
			return err
		}
		r, header, err := c.reviewHunks(ctx, plan.Directory, plan.Path, plan.Scope)
		if err != nil {
			return err
		}
		if r.Head != plan.Head || r.Branch != plan.Branch || r.Fingerprint != plan.Fingerprint {
			return ErrStalePlan
		}
		var patch strings.Builder
		patch.WriteString(header)
		count := 0
		for _, h := range r.Hunks {
			i := sort.SearchStrings(plan.HunkIDs, h.ID)
			if i < len(plan.HunkIDs) && plan.HunkIDs[i] == h.ID {
				patch.WriteString(h.Patch)
				count++
			}
		}
		if count != len(plan.HunkIDs) {
			return ErrInvalidPlan
		}
		args := []string{"-c", "apply.ignoreWhitespace=no", "apply", "--cached", "--whitespace=nowarn"}
		if plan.Scope == DiffStaged {
			args = append(args, "--reverse")
		}
		input := []byte(patch.String())
		check := append(append([]string(nil), args...), "--check", "-")
		if _, err := c.runInput(ctx, plan.Directory, 5*time.Second, input, check...); err != nil {
			return ErrStalePlan
		}
		if _, err := c.runInput(ctx, plan.Directory, 5*time.Second, input, append(args, "-")...); err != nil {
			return errors.Join(ErrUncertain, ctx.Err())
		}
		head, err := c.Head(ctx, plan.Directory)
		if err != nil || head != plan.Head {
			return ErrUncertain
		}
		branch, err := c.Branch(ctx, plan.Directory)
		if err != nil || branch != plan.Branch {
			return ErrUncertain
		}
		return nil
	})
}
