package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckpointPreservesCommitWithoutReset(t *testing.T) {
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
	run("commit", "--allow-empty", "-m", "first")
	first, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	plan := CheckpointPlan{Directory: dir, Branch: "refs/heads/main", Head: first, ID: "operation-123"}
	admit := func(_ context.Context, _ CheckpointPlan, effect func() error) error { return effect() }
	if err := c.CreateCheckpoint(ctx, plan, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatal("missing admission accepted")
	}
	if err := c.CreateCheckpoint(ctx, plan, admit); err != nil {
		t.Fatal(err)
	}
	run("commit", "--allow-empty", "-m", "second")
	second, err := c.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	plan.Head = second
	if err := c.CreateCheckpoint(ctx, plan, admit); !errors.Is(err, ErrUncertain) {
		t.Fatalf("checkpoint overwrite: %v", err)
	}
	oid, err := c.Checkpoint(ctx, dir, plan.ID)
	if err != nil || oid != first {
		t.Fatal("checkpoint lost")
	}
	branch := BranchPlan{Directory: dir, ExpectedBranch: plan.Branch, ExpectedHead: second, Action: CreateBranch, Name: "recovery/operation-123", Target: oid}
	if err := c.ApplyBranch(ctx, branch, func(_ context.Context, _ BranchPlan, effect func() error) error { return effect() }); err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx, dir)
	if err != nil || head != second {
		t.Fatal("recovery changed HEAD")
	}
}

type journalFixture struct {
	mu      sync.Mutex
	records map[string]JournalRecord
	fail    bool
}

func (s *journalFixture) Begin(_ context.Context, r JournalRecord) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[r.ID]; ok {
		return false, nil
	}
	s.records[r.ID] = r
	return true, nil
}

func (s *journalFixture) Finish(ctx context.Context, before, after JournalRecord) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.fail || s.records[before.ID] != before {
		return false, errors.New("cannot persist")
	}
	s.records[after.ID] = after
	return true, nil
}

func TestJournalPreventsRepeatedEffects(t *testing.T) {
	s := &journalFixture{records: make(map[string]JournalRecord)}
	r := JournalRecord{ID: "op", Repository: strings.Repeat("a", 64), PlanDigest: strings.Repeat("b", 64), BeforeHead: strings.Repeat("c", 40)}
	var calls atomic.Int32
	effect := func() error { calls.Add(1); return nil }
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := RunJournaled(context.Background(), s, r, time.Now, effect)
			if err != nil && !errors.Is(err, ErrJournalExists) {
				t.Errorf("journal result: %v", err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 || s.records[r.ID].State != JournalSucceeded {
		t.Fatal("duplicate operation")
	}
	r.ID = "uncertain"
	s.fail = true
	if err := RunJournaled(context.Background(), s, r, time.Now, effect); !errors.Is(err, ErrUncertain) {
		t.Fatalf("lost outcome accepted: %v", err)
	}
	if err := RunJournaled(context.Background(), s, r, time.Now, effect); !errors.Is(err, ErrJournalExists) || calls.Load() != 2 {
		t.Fatal("uncertain operation retried")
	}
}
