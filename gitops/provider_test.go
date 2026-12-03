package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers"
	"github.com/IAPro-Community/IAPro-SDK/providers/spec"
)

type commitProviderFixture struct {
	calls     int
	effectful bool
	output    string
}

func (p *commitProviderFixture) ID() model.ProviderID { return "git-fixture" }
func (p *commitProviderFixture) Detect(context.Context) (providers.Detection, error) {
	return providers.Detection{Installed: true}, nil
}
func (p *commitProviderFixture) Capabilities() model.Capabilities { return model.Capabilities{} }
func (p *commitProviderFixture) MayHaveSideEffects() bool         { return p.effectful }
func (p *commitProviderFixture) Run(_ context.Context, _ providers.RunRequest, emit func(providers.Event) error) (providers.RunResult, error) {
	p.calls++
	tokens := int64(42)
	return providers.RunResult{InputTokens: &tokens}, emit(providers.Event{Kind: providers.EventText, Text: p.output})
}

func TestSuggestWithProviderUsesVerifiedAdmission(t *testing.T) {
	review := CommitReview{
		Preview: StagedPreview{Head: strings.Repeat("a", 40), Fingerprint: strings.Repeat("b", 64), Patch: "+example"},
		Changes: []Change{{Index: "M", Worktree: " ", Path: "file.go"}},
	}
	want := CommitProposal{Fingerprint: review.Preview.Fingerprint, Groups: []CommitGroup{{Message: "fix: update file", Paths: []string{"file.go"}}}}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	adapter := &commitProviderFixture{output: string(raw)}
	reg := providers.NewRegistry(nil)
	if err := reg.Register(providers.ProviderRegistration{Spec: spec.Spec{ID: "git-fixture", DisplayName: "Git fixture"}, Adapter: adapter}); err != nil {
		t.Fatal(err)
	}
	req := providers.RunRequest{RunID: "run", Model: "model", Account: providers.Account{OwnerID: "owner", Scope: model.AccountScope{
		ProviderID: "git-fixture", ProfileID: "profile", AccountID: "account", IdentityVersion: "generation",
	}}}
	ports := providers.RuntimePorts{
		Authorize: func(context.Context, providers.RunRequest) error { return nil },
		WithAdmission: func(ctx context.Context, _ providers.RunRequest, effect func(context.Context) error) error {
			return effect(ctx)
		},
		VerifyAccount: func(context.Context, providers.Account) error { return nil },
	}
	allowed := false
	authorize := func(_ context.Context, req providers.RunRequest, fingerprint string) error {
		if !allowed || fingerprint != review.Preview.Fingerprint || !strings.Contains(req.Prompt, fingerprint) {
			return providers.ErrRunDenied
		}
		return nil
	}
	run := func() (CommitProposal, providers.RunResult, error) {
		return SuggestWithProvider(context.Background(), reg, req, ports, authorize, review, "", 4096)
	}
	if _, _, err := run(); !errors.Is(err, providers.ErrRunDenied) || adapter.calls != 0 {
		t.Fatal("disclosure policy bypassed")
	}
	allowed = true
	adapter.effectful = true
	if _, _, err := run(); !errors.Is(err, providers.ErrRunDenied) || adapter.calls != 0 {
		t.Fatal("effectful adapter accepted")
	}
	adapter.effectful = false
	p, usage, err := run()
	if err != nil || p.Fingerprint != want.Fingerprint || adapter.calls != 1 || usage.InputTokens == nil || *usage.InputTokens != 42 {
		t.Fatalf("verified proposal: %+v %v", p, err)
	}
	adapter.output = "not json"
	if _, usage, err := run(); !errors.Is(err, ErrInvalidPlan) || usage.InputTokens == nil {
		t.Fatal("invalid output or lost usage evidence")
	}
}
