package gitops

import (
	"context"
	"sync"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers"
)

// DisclosureAuthorizer must approve the exact prompt, staged fingerprint,
// provider/model/account, source policy and tool restrictions. It is called
// during both authorization checks in the existing verified runtime.
type DisclosureAuthorizer func(context.Context, providers.RunRequest, string) error

// SuggestWithProvider obtains an advisory commit proposal through the existing
// SDK registry and verified admission boundary. It never creates a session
// binding, retries, switches accounts, stages files or executes a commit.
// Only a host-selected tool-free adapter is eligible. The host owns quota,
// accounting, confidentiality, model selection and sandbox guarantees.
// Return the run result even if output validation fails for usage accounting.
func SuggestWithProvider(ctx context.Context, registry *providers.Registry, request providers.RunRequest, ports providers.RuntimePorts, authorize DisclosureAuthorizer, review CommitReview, issue string, maxBytes int) (CommitProposal, providers.RunResult, error) {
	if registry == nil || authorize == nil || ports.Authorize == nil ||
		request.Prompt != "" || request.SessionID != "" {
		return CommitProposal{}, providers.RunResult{}, providers.ErrRunDenied
	}
	review.Changes = append([]Change(nil), review.Changes...)
	prompt, err := CommitPrompt(review, issue, maxBytes)
	if err != nil {
		return CommitProposal{}, providers.RunResult{}, err
	}
	request.Prompt = prompt
	originalAuthorize := ports.Authorize
	ports.Authorize = func(ctx context.Context, req providers.RunRequest) error {
		if req != request || authorize(ctx, req, review.Preview.Fingerprint) != nil {
			return providers.ErrRunDenied
		}
		return originalAuthorize(ctx, req)
	}
	var mu sync.Mutex
	var output []byte
	overflow := false
	result, err := registry.RunVerifiedReadOnly(ctx, request, ports, func(event providers.Event) error {
		mu.Lock()
		defer mu.Unlock()
		if event.Kind != providers.EventText {
			return nil
		}
		if overflow || len(event.Text) > (64<<10)-len(output) {
			overflow = true
			return ErrInvalidPlan
		}
		output = append(output, event.Text...)
		return nil
	})
	if err != nil {
		return CommitProposal{}, result, err
	}
	mu.Lock()
	defer mu.Unlock()
	if overflow || (result.Failure.Kind != "" && result.Failure.Kind != model.FailureNone) {
		return CommitProposal{}, result, ErrUnavailable
	}
	proposal, err := ParseCommitProposal(output, review.Preview, review.Changes)
	return proposal, result, err
}
