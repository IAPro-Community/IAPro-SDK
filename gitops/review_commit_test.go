package gitops

import (
	"errors"
	"strings"
	"testing"
)

func TestCommitPromptIsBoundedAndStagedOnly(t *testing.T) {
	r := CommitReview{
		Preview: StagedPreview{Head: strings.Repeat("a", 40), Fingerprint: strings.Repeat("b", 64), Patch: "+example"},
		Changes: []Change{{Index: "M", Worktree: " ", Path: "file.go"}},
	}
	prompt, err := CommitPrompt(r, "issue 42", 4096)
	if err != nil || !strings.Contains(prompt, r.Preview.Fingerprint) || !strings.Contains(prompt, "file.go") {
		t.Fatalf("invalid prompt: %v", err)
	}
	if _, err := CommitPrompt(r, "", 10); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("unbounded prompt: %v", err)
	}
	r.Changes = append(r.Changes, Change{Index: "?", Worktree: "?", Path: "secret.txt"})
	if _, err := CommitPrompt(r, "", 4096); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("unstaged path accepted: %v", err)
	}
}

func TestReviewGate(t *testing.T) {
	if g := AssessReview([]Change{}, true, false, false); !g.Allowed {
		t.Fatalf("clean review refused: %+v", g)
	}
	if g := AssessReview(nil, true, false, false); g.Allowed {
		t.Fatal("unknown status accepted")
	}
	g := AssessReview([]Change{{Index: "U", Worktree: "U", Path: ".env"}}, true, true, true)
	if g.Allowed || len(g.Reasons) != 4 {
		t.Fatalf("missing guards: %+v", g)
	}
}
