package gitops

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func TestCheckoutMutationRespectsCallerDeadline(t *testing.T) {
	dir := t.TempDir()
	var observed time.Time
	c := Client{Command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		observed, _ = ctx.Deadline()
		// A missing executable guarantees no real effect; only the context
		// budget supplied to the trusted command factory is under test.
		return exec.CommandContext(ctx, name+"-iapro-nonexistent-fixture", args...)
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	want, _ := ctx.Deadline()
	if err := c.checkoutMutation(ctx, dir, "worktree", "add"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unexpected result: %v", err)
	}
	if !observed.Equal(want) {
		t.Fatalf("caller deadline changed: got %v want %v", observed, want)
	}
	start := time.Now()
	if err := c.checkoutMutation(context.Background(), dir, "worktree", "add"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unexpected result: %v", err)
	}
	if observed.Before(start.Add(checkoutMutationTimeout)) || observed.After(time.Now().Add(checkoutMutationTimeout)) {
		t.Fatal("checkout mutation does not use its bounded budget")
	}
}
