package gitops

import (
	"path"
	"strings"
)

// CommitDraft is a metadata-only suggestion, never authorization to commit.
type CommitDraft struct {
	Message string `json:"message"`
	Files   int    `json:"files"`
}

// SuggestStagedCommit proposes a conservative Conventional Commits subject
// from staged paths only. It does not inspect contents, send data to a model,
// stage changes, infer breaking changes or classify changes as fixes/features.
func SuggestStagedCommit(changes []Change) (CommitDraft, bool) {
	count := 0
	allDocs, allTests := true, true
	for _, change := range changes {
		// Check conflicts before skipping unstaged paths.
		if strings.Contains(change.Index+change.Worktree, "U") ||
			change.Index+change.Worktree == "AA" || change.Index+change.Worktree == "DD" {
			return CommitDraft{}, false
		}
		if change.Index == "" || change.Index == " " || change.Index == "?" || change.Index == "!" {
			continue
		}
		count++
		for _, name := range []string{change.Path, change.OriginalPath} {
			if name == "" {
				continue
			}
			lower := strings.ToLower(name)
			base := path.Base(lower)
			allDocs = allDocs && (strings.HasPrefix(lower, "docs/") || strings.HasSuffix(base, ".md") || strings.HasSuffix(base, ".rst"))
			allTests = allTests && (strings.HasPrefix(lower, "tests/") || strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec."))
		}
	}
	if count == 0 {
		return CommitDraft{}, false
	}
	message := "chore: update staged files"
	if allDocs {
		message = "docs: update documentation"
	} else if allTests {
		message = "test: update automated tests"
	}
	return CommitDraft{Message: message, Files: count}, true
}
