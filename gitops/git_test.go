package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParseStatus(t *testing.T) {
	changes, err := ParseStatus([]byte("R  new name\x00old name\x00?? file\nname\x00"))
	if err != nil || len(changes) != 2 || changes[0].OriginalPath != "old name" || changes[1].Path != "file\nname" {
		t.Fatalf("%+v %v", changes, err)
	}
	if _, err := ParseStatus([]byte("R  new\x00")); err == nil {
		t.Fatal("missing rename source")
	}
}

func TestParseWorktrees(t *testing.T) {
	v, err := ParseWorktrees([]byte("worktree /repo\x00HEAD abc\x00branch refs/heads/main\x00\x00worktree /other dir\x00HEAD def\x00detached\x00locked reason\x00\x00"))
	if err != nil || len(v) != 2 || v[0].Branch != "main" || !v[1].Locked || !v[1].Detached {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestRealRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	dir := t.TempDir()
	c := Client{Command: exec.CommandContext}
	if _, err := c.Status(context.Background(), dir); err == nil {
		t.Fatal("non-repository reported clean")
	}
	cmd := exec.Command("git", "init", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a file"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := c.Status(context.Background(), dir)
	if err != nil || len(v) != 1 || v[0].Path != "a file" {
		t.Fatalf("%+v %v", v, err)
	}
	w, err := c.Worktrees(context.Background(), dir)
	if err != nil || len(w) != 1 {
		t.Fatalf("%+v %v", w, err)
	}
}
