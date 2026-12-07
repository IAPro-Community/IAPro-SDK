package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPreviewMergeKeepsCheckoutUntouched(t *testing.T) {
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
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		run("add", "file.txt")
		run("commit", "-m", value)
	}
	run("init", "-q", "-b", "main")
	write("base")
	base, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run("checkout", "-b", "left")
	write("left")
	left, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run("checkout", "main")
	write("right")
	right, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := c.PreviewMerge(ctx, dir, base, right)
	if err != nil || clean.Conflict || !validOID(clean.Tree) {
		t.Fatalf("clean merge: %+v %v", clean, err)
	}
	result, err := c.PreviewMerge(ctx, dir, left, right)
	if err != nil || !result.Conflict {
		t.Fatalf("conflict preview: %+v %v", result, err)
	}
	head, err := c.Head(ctx, dir)
	if err != nil || head != right {
		t.Fatal("merge preview changed HEAD")
	}
	status, err := c.Status(ctx, dir)
	if err != nil || len(status) != 0 {
		t.Fatal("merge preview changed checkout")
	}
}

func TestRecipeAndRepositoryLeaseIdentity(t *testing.T) {
	if a, b := RepositoryLeaseKey("owner", "repo"), RepositoryLeaseKey("owner", "repo"); a != b || a.AccountID == "repo" || a.Provider != "git-repository" {
		t.Fatal("invalid shared repository lease identity")
	}
	steps, err := Recipe(RecipeDeliver)
	if err != nil || len(steps) == 0 || !steps[len(steps)-1].Approval {
		t.Fatalf("missing delivery review: %+v %v", steps, err)
	}
	if _, err := Recipe("arbitrary-command"); err == nil {
		t.Fatal("unknown recipe accepted")
	}
}
