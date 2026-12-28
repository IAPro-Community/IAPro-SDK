package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitopsExtendedHelpersAndHardening(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	run(repo, "init", "-b", "main")
	run(repo, "config", "user.email", "test@example.com")
	run(repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run(repo, "add", "a.txt")
	run(repo, "commit", "-m", "init")
	base := run(repo, "rev-parse", "HEAD")

	// Plant hostile fsmonitor and external diff configs; hardened client must not execute them.
	marker := filepath.Join(t.TempDir(), "fsmonitor-ran")
	run(repo, "config", "core.fsmonitor", "sh -c 'echo x > "+marker+"'")
	run(repo, "config", "diff.external", "sh -c 'echo diff > "+marker+"'")

	client := Client{Command: exec.CommandContext}
	gotHead, err := client.RevParse(ctx, repo, "--verify", "HEAD")
	if err != nil || gotHead != base {
		t.Fatalf("RevParse got (%q, %v), want %q", gotHead, err, base)
	}
	mb, err := client.MergeBase(ctx, repo, "HEAD", "HEAD")
	if err != nil || mb != base {
		t.Fatalf("MergeBase got (%q, %v), want %q", mb, err, base)
	}
	content, err := client.ShowFile(ctx, repo, "HEAD:a.txt")
	if err != nil || string(content) != "one\n" {
		t.Fatalf("ShowFile got (%q, %v)", string(content), err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	names, err := client.DiffNames(ctx, repo)
	if err != nil || len(names) != 1 || names[0] != "a.txt" {
		t.Fatalf("DiffNames got (%v, %v)", names, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("hostile core.fsmonitor executed!")
	}

	// Detached worktree add + force remove + prune
	wtDir := filepath.Join(t.TempDir(), "wt-detached")
	admitCreate := func(_ context.Context, _ WorktreeCreatePlan, effect func() error) error { return effect() }
	if err := client.WorktreeAddDetached(ctx, WorktreeCreatePlan{Source: repo, Destination: wtDir, Base: base}, admitCreate); err != nil {
		t.Fatalf("WorktreeAddDetached: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, "dirty.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	admitRemove := func(_ context.Context, _ WorktreeRemovePlan, effect func() error) error { return effect() }
	if err := client.WorktreeRemoveForce(ctx, WorktreeRemovePlan{Source: repo, Target: wtDir}, admitRemove); err != nil {
		t.Fatalf("WorktreeRemoveForce: %v", err)
	}
	if err := client.WorktreePrune(ctx, repo); err != nil {
		t.Fatalf("WorktreePrune: %v", err)
	}
}
