package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHistoryActionsRequireCheckpointAndCleanState(t *testing.T) {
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
	run("init", "-q", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	run("commit", "--allow-empty", "-m", "base")
	base, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run("checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "feature.txt")
	run("commit", "-m", "feature")
	target, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run("checkout", "main")
	admit := func(_ context.Context, _ HistoryPlan, effect func() error) error { return effect() }
	checkpoint := func(head, id string) {
		t.Helper()
		p := CheckpointPlan{Directory: dir, Branch: "refs/heads/main", Head: head, ID: id}
		if err := c.CreateCheckpoint(ctx, p, func(_ context.Context, _ CheckpointPlan, effect func() error) error { return effect() }); err != nil {
			t.Fatal(err)
		}
	}
	plan := HistoryPlan{Directory: dir, Branch: "refs/heads/main", ExpectedHead: base, Target: target, Action: CherryPickCommit, CheckpointID: "before-pick"}
	if err := c.ApplyHistory(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("missing checkpoint: %v", err)
	}
	checkpoint(base, plan.CheckpointID)
	if err := c.ApplyHistory(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	picked, err := c.Head(ctx, dir)
	if err != nil || picked == base {
		t.Fatal("cherry pick did not create commit")
	}
	plan.ExpectedHead, plan.Target, plan.Action, plan.CheckpointID = picked, picked, RevertCommit, "before-revert"
	checkpoint(picked, plan.CheckpointID)
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyHistory(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("dirty operation accepted: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyHistory(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "feature.txt")); !os.IsNotExist(err) {
		t.Fatalf("revert did not remove feature: %v", err)
	}
}
