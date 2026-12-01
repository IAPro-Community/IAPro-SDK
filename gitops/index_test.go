package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestIndexActionsRealRepository(t *testing.T) {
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
	run := func(args ...string) {
		t.Helper()
		cmd := command(ctx, "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	run("commit", "--allow-empty", "-m", "initial")
	for _, name := range []string{"a file.txt", "other.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("content\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ref, err := c.Branch(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	plan := func(action IndexAction, paths ...string) IndexPlan {
		t.Helper()
		p, err := c.PreviewStaged(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		return IndexPlan{Directory: dir, Branch: ref, ExpectedHead: p.Head, ExpectedFingerprint: p.Fingerprint, Action: action, Paths: paths}
	}
	admit := func(_ context.Context, _ IndexPlan, effect func() error) error { return effect() }
	stage := plan(Stage, "a file.txt")
	if err := c.ApplyIndex(ctx, stage, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("missing admission: %v", err)
	}
	if err := c.ApplyIndex(ctx, plan(Stage, "."), admit); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("directory path accepted: %v", err)
	}
	if err := c.ApplyIndex(ctx, stage, admit); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyIndex(ctx, stage, admit); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("stale stage replay: %v", err)
	}
	if err := c.ApplyIndex(ctx, plan(Unstage, "a file.txt"), admit); err != nil {
		t.Fatal(err)
	}
	p, err := c.PreviewStaged(ctx, dir)
	if err != nil || p.Patch != "" {
		t.Fatalf("unstage failed: %v", err)
	}
	if err := c.ApplyIndex(ctx, plan(Stage, "a file.txt"), admit); err != nil {
		t.Fatal(err)
	}
	commit := plan(Commit)
	commit.Message = "chore: add selected file"
	if err := c.ApplyIndex(ctx, commit, admit); err != nil {
		t.Fatal(err)
	}
	changes, err := c.Status(ctx, dir)
	if err != nil || len(changes) != 1 || changes[0].Path != "other.txt" || changes[0].Index != "?" {
		t.Fatalf("unselected work was changed: %+v %v", changes, err)
	}
	if err := c.ApplyIndex(ctx, commit, admit); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("stale commit replay: %v", err)
	}
}

func TestLiteralPaths(t *testing.T) {
	for _, p := range []string{"", ".", "..", "../outside", "/root", "a/../b", "a//b", "a\x00b"} {
		if validPath(p) {
			t.Fatalf("invalid path accepted: %q", p)
		}
	}
	for _, p := range []string{"a file.txt", "-option", "dir/a[1].txt"} {
		if !validPath(p) {
			t.Fatalf("literal path refused: %q", p)
		}
	}
}
