package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryReviewAndSync(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	ctx := context.Background()
	dir := t.TempDir()
	c := Client{Command: exec.CommandContext}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	run("commit", "--allow-empty", "-m", "initial")
	base, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run("branch", "feature/base")
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("staged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "file.txt")
	if err := os.WriteFile(file, []byte("working\n"), 0600); err != nil {
		t.Fatal(err)
	}
	staged, err := c.Diff(ctx, dir, DiffStaged)
	if err != nil || !strings.Contains(staged, "+staged") || strings.Contains(staged, "+working") {
		t.Fatalf("staged diff: %v %q", err, staged)
	}
	unstaged, err := c.Diff(ctx, dir, DiffUnstaged)
	if err != nil || !strings.Contains(unstaged, "+working") {
		t.Fatalf("unstaged diff: %v %q", err, unstaged)
	}
	run("commit", "-m", "feat: add file")
	head, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	history, err := c.History(ctx, dir, head, 0, 2)
	if err != nil || len(history.Commits) != 2 || history.Commits[0].OID != head || len(history.Commits[0].Parents) != 1 || history.Commits[0].Parents[0] != base {
		t.Fatalf("history: %+v %v", history, err)
	}
	refs, err := c.Refs(ctx, dir)
	if err != nil || len(refs) != 2 {
		t.Fatalf("refs: %+v %v", refs, err)
	}
	d, err := c.Compare(ctx, dir, head, base)
	if err != nil || d.Ahead != 1 || d.Behind != 0 || AdviseSync(d, true, true) != SyncPush || AdviseSync(d, false, true) != SyncUnknown {
		t.Fatalf("divergence: %+v %v", d, err)
	}
	target := filepath.Join(t.TempDir(), "linked")
	run("worktree", "add", target, "feature/base")
	a, err := c.Repository(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Repository(ctx, target)
	if err != nil || a.CommonDir != b.CommonDir || a.GitDir == b.GitDir {
		t.Fatalf("repository identity: %+v %+v %v", a, b, err)
	}
}

func TestCommitProposalAndBranch(t *testing.T) {
	preview := StagedPreview{Head: strings.Repeat("a", 40), Fingerprint: strings.Repeat("b", 64), Patch: "patch"}
	changes := []Change{{Index: "M", Worktree: " ", Path: "app.go"}, {Index: "A", Worktree: " ", Path: "docs/a.md"}, {Index: "?", Worktree: "?", Path: "secret.txt"}}
	p := CommitProposal{Fingerprint: preview.Fingerprint, Groups: []CommitGroup{{Message: "fix: update app", Paths: []string{"app.go"}}, {Message: "docs: update guide", Paths: []string{"docs/a.md"}}}}
	parse := func(p CommitProposal) error {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = ParseCommitProposal(raw, preview, changes)
		return err
	}
	if err := parse(p); err != nil {
		t.Fatal(err)
	}
	p.Groups[1].Paths = []string{"secret.txt"}
	if err := parse(p); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("unstaged path accepted: %v", err)
	}
	p.Groups[1].Paths = []string{"app.go"}
	if err := parse(p); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("duplicate path accepted: %v", err)
	}
	p.Fingerprint = strings.Repeat("c", 64)
	if err := parse(p); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("stale proposal: %v", err)
	}
	if got, err := SuggestBranch("fix", "ISSUE-123", "Add Git review!"); err != nil || got != "fix/issue-123-add-git-review" {
		t.Fatalf("branch: %q %v", got, err)
	}
}
