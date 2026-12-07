package gitops

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/IAPro-Community/IAPro-SDK/lease"
)

// RepositoryLeaseKey reuses the shared coordinator. The host must supply the
// same physical repository identity and canonical OS owner across products,
// not a user alias, path spelling, branch or worktree ID. Git itself and tools
// outside participating hosts do not respect this lease.
func RepositoryLeaseKey(owner, physicalIdentity string) lease.Key {
	if owner == "" || physicalIdentity == "" {
		return lease.Key{}
	}
	sum := sha256.Sum256([]byte(physicalIdentity))
	return lease.Key{OwnerID: owner, Provider: "git-repository", AccountID: hex.EncodeToString(sum[:])}
}

type RecipeKind string

const (
	RecipeStart   RecipeKind = "start_feature"
	RecipeCommit  RecipeKind = "safe_commit"
	RecipeDeliver RecipeKind = "finish_feature"
	RecipeCleanup RecipeKind = "cleanup_worktree"
)

type RecipeStep struct {
	ID       string `json:"id"`
	Approval bool   `json:"approval"`
}

// Recipe is a declarative checklist, not a second workflow engine. All
// effects, state, user gates, evidence and retries are owned by the host.
func Recipe(kind RecipeKind) ([]RecipeStep, error) {
	switch kind {
	case RecipeStart:
		return []RecipeStep{{ID: "observe_repository"}, {ID: "suggest_branch"}, {ID: "approve_create_worktree", Approval: true}}, nil
	case RecipeCommit:
		return []RecipeStep{{ID: "observe_workspace"}, {ID: "review_selected_paths", Approval: true}, {ID: "stage"},
			{ID: "review_staged_diff"}, {ID: "check_policy_and_secrets"}, {ID: "suggest_commit"}, {ID: "approve_commit", Approval: true}}, nil
	case RecipeDeliver:
		return []RecipeStep{{ID: "observe_workspace"}, {ID: "verify_tests"}, {ID: "check_policy_and_secrets"}, {ID: "review_staged_diff"},
			{ID: "approve_commit", Approval: true}, {ID: "refresh_upstream"}, {ID: "review_divergence"}, {ID: "approve_push", Approval: true},
			{ID: "draft_pull_request"}, {ID: "approve_pull_request", Approval: true}}, nil
	case RecipeCleanup:
		return []RecipeStep{{ID: "verify_quiescence"}, {ID: "verify_integration"}, {ID: "verify_cleanliness"}, {ID: "approve_remove_worktree", Approval: true}}, nil
	default:
		return nil, ErrInvalidPlan
	}
}
