package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBranchPlansRealRepository(t *testing.T) {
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
	run("commit", "--allow-empty", "-m", "base")
	head, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ context.Context, _ BranchPlan, effect func() error) error { return effect() }
	plan := BranchPlan{Directory: dir, ExpectedBranch: "refs/heads/main", ExpectedHead: head, Action: CreateBranch, Name: "feature/task", Target: head}
	if err := c.ApplyBranch(ctx, plan, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("missing admission: %v", err)
	}
	if err := c.ApplyBranch(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	plan.Action = SwitchBranch
	if err := os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyBranch(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("dirty switch accepted: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "dirty.txt")); err != nil {
		t.Fatal(err)
	}
	plan.Action = AttachBranch
	plan.Destination = filepath.Join(t.TempDir(), "linked")
	if err := c.ApplyBranch(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	plan.Action = SwitchBranch
	plan.Destination = ""
	if err := c.ApplyBranch(ctx, plan, admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("occupied branch accepted: %v", err)
	}
}
