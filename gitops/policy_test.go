package gitops

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectPolicyAndSecretHints(t *testing.T) {
	fingerprint := strings.Repeat("a", 64)
	policy := ProjectPolicy{ProtectedRefs: []string{"refs/heads/main"}, AllowedBranchPrefix: []string{"feature/"}, ConventionalCommits: true, RequireIssue: true, RequireSecretReview: true}
	input := PolicyInput{Operation: PolicyCommit, TargetRef: "refs/heads/feature/task", Message: "feat: update task\n\nRefs #42", Issue: "#42", Observed: true, Changes: []Change{}, SecretReviewPassed: true, ReviewedFingerprint: fingerprint, CurrentFingerprint: fingerprint}
	if g := EvaluatePolicy(policy, input); !g.Allowed {
		t.Fatalf("valid policy denied: %+v", g)
	}
	input.TargetRef = "refs/heads/main"
	if g := EvaluatePolicy(policy, input); g.Allowed {
		t.Fatal("protected target accepted")
	}
	input.TargetRef = "refs/heads/feature/task"
	input.CurrentFingerprint = strings.Repeat("b", 64)
	if g := EvaluatePolicy(policy, input); g.Allowed {
		t.Fatal("stale secret review accepted")
	}
	input.Operation = PolicyCreateBranch
	input.TargetRef = "refs/heads/unapproved/task"
	if g := EvaluatePolicy(policy, input); g.Allowed {
		t.Fatal("unapproved prefix accepted")
	}
	fake := "ghp_" + strings.Repeat("X", 36)
	patch := "diff --git a/file b/file\n--- a/file\n+++ b/file\n@@ -1 +1 @@\n-removed\n+token=" + fake + "\n"
	review := ScanAddedSecrets(patch)
	if !review.Complete || len(review.Hints) != 1 || review.Hints[0].Rule != "github_token" {
		t.Fatalf("missing hint: %+v", review)
	}
	encoded, err := json.Marshal(review)
	if err != nil || strings.Contains(string(encoded), fake) {
		t.Fatal("credential exposed")
	}
	if got := ScanAddedSecrets("GIT binary patch\nliteral 10\n"); got.Complete {
		t.Fatal("binary patch reported completely reviewed")
	}
}
