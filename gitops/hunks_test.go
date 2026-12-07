package gitops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHunkStageAndUnstageRealRepository(t *testing.T) {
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
	run("config", "core.autocrlf", "false")
	const name = "file with spaces.txt"
	var original strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&original, "line %02d\n", i)
	}
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(original.String())
	run("add", "--", name)
	run("commit", "-m", "base")
	modified := strings.ReplaceAll(strings.ReplaceAll(original.String(), "line 03", "first change"), "line 30", "second change")
	write(modified)
	r, err := c.ReviewHunks(ctx, dir, name, DiffUnstaged)
	if err != nil || len(r.Hunks) != 2 {
		t.Fatalf("review: %+v %v", r, err)
	}
	plan := HunkPlan{Directory: dir, Path: name, Scope: r.Scope, Head: r.Head, Branch: r.Branch, Fingerprint: r.Fingerprint, HunkIDs: []string{r.Hunks[0].ID}}
	admit := func(_ context.Context, _ HunkPlan, effect func() error) error { return effect() }
	if err := c.ApplyHunks(ctx, plan, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatal("missing admission accepted")
	}
	write(modified + "late change\n")
	if err := c.ApplyHunks(ctx, plan, admit); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("stale working patch accepted: %v", err)
	}
	write(modified)
	if err := c.ApplyHunks(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	staged, err := c.Diff(ctx, dir, DiffStaged)
	if err != nil || !strings.Contains(staged, "+first change") || strings.Contains(staged, "+second change") {
		t.Fatalf("wrong staged content: %q %v", staged, err)
	}
	r, err = c.ReviewHunks(ctx, dir, name, DiffStaged)
	if err != nil || len(r.Hunks) != 1 {
		t.Fatalf("staged review: %+v %v", r, err)
	}
	plan = HunkPlan{Directory: dir, Path: name, Scope: r.Scope, Head: r.Head, Branch: r.Branch, Fingerprint: r.Fingerprint, HunkIDs: []string{r.Hunks[0].ID}}
	if err := c.ApplyHunks(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	staged, err = c.Diff(ctx, dir, DiffStaged)
	if err != nil || staged != "" {
		t.Fatalf("unstage failed: %q %v", staged, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || string(data) != modified {
		t.Fatal("working file was modified")
	}
}
