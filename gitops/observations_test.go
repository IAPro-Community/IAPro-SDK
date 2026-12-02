package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryRefsAndCompareRealRepository(t *testing.T) {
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
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "old file.txt"), []byte("contents\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "--", "old file.txt")
	run("commit", "-m", "initial")
	base, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	run("branch", "feature/review")
	run("mv", "--", "old file.txt", "new file.txt")
	run("commit", "-m", "rename file")
	target, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.History(ctx, dir, target, 0, 1)
	if err != nil || len(page.Commits) != 1 || page.Commits[0].OID != target ||
		page.Commits[0].Subject != "rename file" || !page.HasMore || page.NextOffset == nil || *page.NextOffset != 1 ||
		len(page.Commits[0].Parents) != 1 || page.Commits[0].Parents[0] != base {
		t.Fatalf("first history page: %+v %v", page, err)
	}
	run("commit", "--allow-empty", "-m", "new head")
	page, err = c.History(ctx, dir, target, *page.NextOffset, 1)
	if err != nil || len(page.Commits) != 1 || page.Commits[0].OID != base || page.HasMore || page.NextOffset != nil {
		t.Fatalf("anchored history: %+v %v", page, err)
	}
	refs, err := c.LocalBranches(ctx, dir, 1)
	if err != nil || len(refs.Branches) != 1 || refs.Branches[0].Ref != "refs/heads/feature/review" ||
		refs.Branches[0].OID != base || !refs.Truncated {
		t.Fatalf("refs: %+v %v", refs, err)
	}
	refs, err = c.LocalBranches(ctx, dir, 2)
	if err != nil || len(refs.Branches) != 2 || refs.Truncated {
		t.Fatalf("all refs: %+v %v", refs, err)
	}
	changes, err := c.CompareCommits(ctx, dir, base, target)
	if err != nil || len(changes) != 1 || changes[0].Status != "R" ||
		changes[0].OriginalPath != "old file.txt" || changes[0].Path != "new file.txt" ||
		changes[0].Similarity == nil || *changes[0].Similarity != 100 {
		t.Fatalf("compare: %+v %v", changes, err)
	}
	changes, err = c.CompareCommits(ctx, dir, target, target)
	if err != nil || changes == nil || len(changes) != 0 {
		t.Fatalf("empty compare: %+v %v", changes, err)
	}
	if _, err := c.CompareCommits(ctx, dir, "HEAD", target); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("moving ref accepted: %v", err)
	}
	if _, err := c.History(ctx, dir, target, -1, 1); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("invalid pagination accepted: %v", err)
	}
	if _, err := c.LocalBranches(ctx, dir, MaxBranchList+1); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("unbounded ref list accepted: %v", err)
	}
}

func TestObservationParsersFailClosed(t *testing.T) {
	oid := strings.Repeat("a", 40)
	for _, invalid := range []string{oid + "\x00\x00invalid\x00subject\x00", oid + "\x00\x001\x00subject", "bad\x00\x001\x00subject\x00"} {
		if _, err := parseHistory([]byte(invalid)); err == nil {
			t.Fatalf("invalid history accepted: %q", invalid)
		}
	}
	for _, invalid := range []string{"R100\x00old\x00", "R101\x00old\x00new\x00", "R+1\x00old\x00new\x00", "M\x00file", "M2\x00file\x00", "Z\x00file\x00"} {
		if _, err := parseCommitChanges([]byte(invalid)); err == nil {
			t.Fatalf("invalid diff accepted: %q", invalid)
		}
	}
	changes, err := parseCommitChanges([]byte("R099\x00old\tname\x00new\nname\x00M\x00other\x00"))
	if err != nil || len(changes) != 2 || changes[0].Path != "new\nname" || changes[0].OriginalPath != "old\tname" {
		t.Fatalf("literal paths lost: %+v %v", changes, err)
	}
	if _, err := parseBranches([]byte("refs/tags/tag\x00" + oid + "\n")); err == nil {
		t.Fatal("tag returned as local branch")
	}
}

func TestExactCommitObjectFormat(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			init := exec.Command("git", "init", "-q", "-b", "main", "--object-format="+format, dir)
			if out, err := init.CombinedOutput(); err != nil {
				if format == "sha256" && (strings.Contains(string(out), "unknown option") || strings.Contains(string(out), "unknown hash algorithm")) {
					t.Skip("Git SHA-256 unsupported")
				}
				t.Fatalf("init: %s: %v", out, err)
			}
			run := func(args ...string) {
				t.Helper()
				cmd := exec.CommandContext(ctx, "git", args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %s: %v", args, out, err)
				}
			}
			run("commit", "--allow-empty", "-m", "initial")
			c := Client{Command: exec.CommandContext}
			oid, err := c.Head(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			page, err := c.History(ctx, dir, oid, 0, 1)
			if err != nil || len(page.Commits) != 1 || page.Commits[0].OID != oid {
				t.Fatalf("exact OID: %+v %v", page, err)
			}
			if _, err := c.CompareCommits(ctx, dir, oid, oid); err != nil {
				t.Fatal(err)
			}
			fake := strings.Repeat("a", len(oid))
			if fake == oid {
				fake = strings.Repeat("b", len(oid))
			}
			run("update-ref", "refs/heads/"+fake, oid)
			invalid := []string{fake, oid[:12]}
			if format == "sha256" {
				invalid = append(invalid, oid[:40], strings.Repeat("c", 40))
				run("update-ref", "refs/heads/"+strings.Repeat("c", 40), oid)
			} else {
				invalid = append(invalid, strings.Repeat("c", 64))
				run("update-ref", "refs/heads/"+strings.Repeat("c", 64), oid)
			}
			for _, ref := range invalid {
				if _, err := c.History(ctx, dir, ref, 0, 1); !errors.Is(err, ErrInvalidPlan) {
					t.Fatalf("non-exact anchor %q: %v", ref, err)
				}
				if _, err := c.CompareCommits(ctx, dir, oid, ref); !errors.Is(err, ErrInvalidPlan) {
					t.Fatalf("non-exact target %q: %v", ref, err)
				}
			}
		})
	}
}
