package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSyncAgainstLocalBareRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	ctx := context.Background()
	dir := t.TempDir()
	remote := filepath.Join(t.TempDir(), "remote.git")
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
	run(dir, "init", "-q", "-b", "main")
	run(dir, "init", "--bare", "-q", remote)
	run(dir, "commit", "--allow-empty", "-m", "base")
	run(dir, "remote", "add", "origin", remote)
	base, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ context.Context, _ SyncPlan, effect func() error) error { return effect() }
	plan := SyncPlan{Directory: dir, ExpectedBranch: "refs/heads/main", ExpectedHead: base, Action: PushRemote, Remote: "origin", RemoteBranch: "main"}
	if err := c.ApplySync(ctx, plan, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("missing admission: %v", err)
	}
	if err := c.ApplySync(ctx, plan, admit); err != nil {
		t.Fatalf("push: %v", err)
	}
	plan.Action = FetchRemote
	if err := c.ApplySync(ctx, plan, admit); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	refs, err := c.Refs(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ref := range refs {
		if ref.Name == "refs/remotes/origin/main" && ref.OID == base {
			found = true
		}
	}
	if !found {
		t.Fatal("tracking ref missing")
	}
	run(dir, "checkout", "-b", "next")
	run(dir, "commit", "--allow-empty", "-m", "next")
	next, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run(dir, "checkout", "main")
	ff := SyncPlan{Directory: dir, ExpectedBranch: "refs/heads/main", ExpectedHead: base, Action: FastForward, Target: next}
	if err := c.ApplySync(ctx, ff, admit); err != nil {
		t.Fatalf("fast forward: %v", err)
	}
	if err := c.ApplySync(ctx, ff, admit); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("stale fast forward: %v", err)
	}
}
