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

func TestClientHardensRepoConfigByDefault(t *testing.T) {
	var got []string
	factory := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		got = append([]string{name}, args...)
		return exec.CommandContext(ctx, "true")
	}
	dir := t.TempDir()
	if _, err := (Client{Command: factory}).Status(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, a := range got {
		joined += a + "\x00"
	}
	for _, want := range []string{"core.fsmonitor=", "core.hooksPath=", "protocol.ext.allow=never", "credential.helper=", "commit.gpgsign=false"} {
		found := false
		for _, a := range got {
			if len(a) >= len(want) && a[:len(want)] == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("hardening %q missing from argv %q", want, got)
		}
	}
	// Explicit opt-in restores repository configuration untouched.
	got = nil
	if _, err := (Client{Command: factory, TrustRepoConfig: true}).Status(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	for _, a := range got {
		if a == "core.fsmonitor=" {
			t.Fatalf("TrustRepoConfig must not inject hardening: %q", got)
		}
	}
}

func TestStatusDoesNotRunRepoFsmonitorOrHooks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	run("init", "-q", ".")
	marker := filepath.Join(dir, "PWNED")
	script := filepath.Join(dir, "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run("config", "core.fsmonitor", script)
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	c := Client{Command: exec.CommandContext}
	if _, err := c.Status(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("repository fsmonitor executed during Status")
	}
}

func FuzzParseStatus(f *testing.F) {
	f.Add([]byte("R  new name\x00old name\x00?? file\nname\x00"))
	f.Add([]byte(" M modified\x00"))
	f.Add([]byte(""))
	f.Add([]byte("\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, out []byte) {
		changes, err := ParseStatus(out)
		if err == nil && len(out) > 0 && out[len(out)-1] != 0 {
			t.Fatalf("accepted unterminated status %q -> %+v", out, changes)
		}
	})
}

func FuzzParseWorktrees(f *testing.F) {
	f.Add([]byte("worktree /repo\x00HEAD abc\x00branch refs/heads/main\x00\x00"))
	f.Add([]byte(""))
	f.Add([]byte("worktree\x00\x00"))
	f.Fuzz(func(t *testing.T, out []byte) {
		_, _ = ParseWorktrees(out) // must never panic on hostile input
	})
}
