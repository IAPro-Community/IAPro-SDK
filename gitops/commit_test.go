package gitops

import (
	"io"
	"strings"
	"testing"
)

func TestBoundedOutput(t *testing.T) {
	var out limitedBuffer
	if _, err := io.Copy(&out, strings.NewReader(strings.Repeat("x", maxOutput+1))); err == nil {
		t.Fatal("oversized output accepted")
	}
	if out.buf.Len() > maxOutput {
		t.Fatal("output exceeded cap")
	}
}

func TestSuggestStagedCommit(t *testing.T) {
	changes := []Change{{Index: "M", Worktree: " ", Path: "docs/a.md"}, {Index: "?", Worktree: "?", Path: "app.go"}}
	draft, ok := SuggestStagedCommit(changes)
	if !ok || draft.Message != "docs: update documentation" || draft.Files != 1 {
		t.Fatalf("%+v %v", draft, ok)
	}
	if _, ok := SuggestStagedCommit(changes[1:]); ok {
		t.Fatal("unstaged changes suggested")
	}
	if _, ok := SuggestStagedCommit([]Change{{Index: "A", Worktree: "A", Path: "conflict"}}); ok {
		t.Fatal("unmerged changes suggested")
	}
}
