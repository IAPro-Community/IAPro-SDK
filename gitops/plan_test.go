package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStagedPreviewAndCreateWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	ctx := context.Background()
	dir := t.TempDir()
	client := Client{Command: exec.CommandContext}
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
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "file.txt")
	one, err := client.PreviewStaged(ctx, dir)
	if err != nil || one.Patch == "" || len(one.Fingerprint) != 64 {
		t.Fatalf("invalid preview: %+v %v", one, err)
	}
	if err := os.WriteFile(file, []byte("second\n"), 0600); err != nil {
		t.Fatal(err)
	}
	two, err := client.PreviewStaged(ctx, dir)
	if err != nil || two.Fingerprint != one.Fingerprint {
		t.Fatal("unstaged change modified staged fingerprint")
	}
	run("add", "file.txt")
	three, err := client.PreviewStaged(ctx, dir)
	if err != nil || three.Fingerprint == one.Fingerprint {
		t.Fatal("staged change did not modify fingerprint")
	}
	dest := filepath.Join(t.TempDir(), "isolated checkout")
	plan := WorktreeCreatePlan{Source: dir, Destination: dest, Branch: "feature/isolated", Base: one.Head}
	if err := client.CreateWorktree(ctx, plan, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("missing admission: %v", err)
	}
	denied := errors.New("denied")
	if err := client.CreateWorktree(ctx, plan, func(context.Context, WorktreeCreatePlan, func() error) error {
		return denied
	}); !errors.Is(err, denied) {
		t.Fatalf("denied plan: %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("denied operation created destination")
	}
	var late func() error
	if err := client.CreateWorktree(ctx, plan, func(_ context.Context, _ WorktreeCreatePlan, effect func() error) error {
		late = effect
		return nil
	}); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("admission without effect reported success: %v", err)
	}
	if err := late(); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("late invocation accepted: %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("late invocation created destination")
	}
	admit := func(_ context.Context, got WorktreeCreatePlan, effect func() error) error {
		if got != plan {
			t.Fatal("wrong plan admitted")
		}
		return effect()
	}
	if err := client.CreateWorktree(ctx, plan, func(_ context.Context, _ WorktreeCreatePlan, effect func() error) error {
		if err := effect(); err != nil {
			return err
		}
		if err := effect(); !errors.Is(err, ErrInvalidPlan) {
			t.Fatalf("duplicate invocation: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	trees, err := client.Worktrees(ctx, dir)
	if err != nil || len(trees) != 2 || trees[1].Head != one.Head || trees[1].Branch != plan.Branch {
		t.Fatalf("unexpected worktrees: %+v %v", trees, err)
	}
	if err := client.CreateWorktree(ctx, plan, admit); !errors.Is(err, ErrUncertain) {
		t.Fatalf("existing branch must not be overwritten: %v", err)
	}
}
