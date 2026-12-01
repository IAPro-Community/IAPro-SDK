package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRemoveWorktreeRequiresCleanIntegratedCheckout(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	ctx := context.Background()
	dir := t.TempDir()
	command := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		return cmd
	}
	c := Client{Command: command}
	run := func(where string, args ...string) {
		t.Helper()
		cmd := command(ctx, "git", args...)
		cmd.Dir = where
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run(dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("cache.tmp\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run(dir, "add", ".gitignore")
	run(dir, "commit", "-m", "initial")
	base, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "linked")
	run(dir, "worktree", "add", "-b", "feature/removal", target)
	plan := WorktreeRemovePlan{Source: dir, Target: target, ExpectedHead: base, IntegrationCommit: base}
	admit := func(_ context.Context, _ WorktreeRemovePlan, effect func() error) error { return effect() }
	if err := c.RemoveWorktree(ctx, plan, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("missing admission: %v", err)
	}
	ignored := filepath.Join(target, "cache.tmp")
	if err := os.WriteFile(ignored, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveWorktree(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("ignored data was not protected: %v", err)
	}
	if err := os.Remove(ignored); err != nil {
		t.Fatal(err)
	}
	run(target, "commit", "--allow-empty", "-m", "unmerged change")
	newHead, err := c.Head(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	plan.ExpectedHead = newHead
	if err := c.RemoveWorktree(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("unmerged head was not protected: %v", err)
	}
	run(dir, "merge", "--ff-only", "feature/removal")
	plan.IntegrationCommit = newHead
	run(dir, "worktree", "lock", target)
	if err := c.RemoveWorktree(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("locked worktree was not protected: %v", err)
	}
	run(dir, "worktree", "unlock", target)
	if err := c.RemoveWorktree(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target still exists: %v", err)
	}
	run(dir, "show-ref", "--verify", "refs/heads/feature/removal")
}
