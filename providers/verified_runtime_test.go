// SPDX-License-Identifier: MIT

package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers/spec"
)

type runtimeFixtureAdapter struct {
	calls  int
	resume bool
}

func (a *runtimeFixtureAdapter) ID() model.ProviderID { return "fixture" }
func (a *runtimeFixtureAdapter) Detect(context.Context) (Detection, error) {
	return Detection{Installed: true}, nil
}
func (a *runtimeFixtureAdapter) Capabilities() model.Capabilities {
	return model.Capabilities{Login: true, Usage: true, Resume: true, CrossAccountResume: true, HotAccountSwitch: true}
}
func (a *runtimeFixtureAdapter) MayHaveSideEffects() bool { return true }
func (a *runtimeFixtureAdapter) CanResume(context.Context, Account, string) (bool, error) {
	return a.resume, nil
}
func (a *runtimeFixtureAdapter) Run(_ context.Context, req RunRequest, emit func(Event) error) (RunResult, error) {
	a.calls++
	return RunResult{SessionID: req.SessionID}, emit(Event{Kind: EventText, Text: "fixture"})
}

func TestCatalogRequiresPolicyAndActualPorts(t *testing.T) {
	r := NewRegistry(nil)
	a := &runtimeFixtureAdapter{}
	if err := r.Register(ProviderRegistration{Spec: spec.Spec{ID: "fixture", DisplayName: "Fixture"}, Adapter: a}); err != nil {
		t.Fatal(err)
	}
	if got := r.Catalog(nil); len(got) != 0 {
		t.Fatal("catalog exposed without policy")
	}
	got := r.Catalog(func(id string) bool { return id == "fixture" })
	if len(got) != 1 || got[0].ID != "fixture" || !got[0].Execution || !got[0].Capabilities.Resume ||
		got[0].Capabilities.Login || got[0].Capabilities.Usage || got[0].Capabilities.CrossAccountResume || got[0].Capabilities.HotAccountSwitch {
		t.Fatalf("incorrect catalog: %+v", got)
	}
}

func TestRunVerifiedRequiresExactSessionIdentityAndAdmission(t *testing.T) {
	r := NewRegistry(nil)
	a := &runtimeFixtureAdapter{resume: true}
	if err := r.Register(ProviderRegistration{Spec: spec.Spec{ID: "fixture"}, Adapter: a}); err != nil {
		t.Fatal(err)
	}
	req := RunRequest{RunID: "run", Model: "model", SessionID: "session",
		Account: Account{OwnerID: "owner", Scope: model.AccountScope{
			ProviderID: "fixture", ProfileID: "profile", AccountID: "physical", IdentityVersion: "generation",
		}}}
	binding := SessionBinding{Account: req.Account, SessionID: req.SessionID}
	verified := true
	ports := RuntimePorts{
		Authorize: func(context.Context, RunRequest) error { return nil },
		WithAdmission: func(ctx context.Context, _ RunRequest, run func(context.Context) error) error {
			return run(ctx)
		},
		VerifyAccount: func(context.Context, Account) error {
			if !verified {
				return ErrIdentityMismatch
			}
			return nil
		},
		LoadSession: func(context.Context, Account, string) (SessionBinding, error) {
			return binding, nil
		},
	}
	emit := func(Event) error { return nil }
	binding.Account.Scope.IdentityVersion = "old"
	if _, err := r.RunVerified(context.Background(), req, ports, emit); !errors.Is(err, ErrSessionUnverified) || a.calls != 0 {
		t.Fatal("old generation resumed")
	}
	binding.Account = req.Account
	verified = false
	if _, err := r.RunVerified(context.Background(), req, ports, emit); !errors.Is(err, ErrIdentityMismatch) || a.calls != 0 {
		t.Fatal("unverified account dispatched")
	}
	verified = true
	a.resume = false
	if _, err := r.RunVerified(context.Background(), req, ports, emit); !errors.Is(err, ErrSessionUnverified) || a.calls != 0 {
		t.Fatal("provider refusal ignored")
	}
	a.resume = true
	if _, err := r.RunVerified(context.Background(), req, ports, emit); err != nil || a.calls != 1 {
		t.Fatal("verified same-account resume rejected", err)
	}
	ports.WithAdmission = func(context.Context, RunRequest, func(context.Context) error) error { return nil }
	if _, err := r.RunVerified(context.Background(), req, ports, emit); !errors.Is(err, ErrRunDenied) || a.calls != 1 {
		t.Fatal("missing admission accepted")
	}
}

func TestRunVerifiedAdmissionCannotSwallowOrRepeatEffect(t *testing.T) {
	ctx := context.Background()
	r := NewRegistry(nil)
	a := &runtimeFixtureAdapter{}
	if err := r.Register(ProviderRegistration{Spec: spec.Spec{ID: "fixture"}, Adapter: a}); err != nil {
		t.Fatal(err)
	}
	req := RunRequest{RunID: "run", Model: "model", Account: Account{OwnerID: "owner", Scope: model.AccountScope{
		ProviderID: "fixture", ProfileID: "profile", AccountID: "physical", IdentityVersion: "generation",
	}}}
	var late func(context.Context) error
	ports := RuntimePorts{
		Authorize:     func(context.Context, RunRequest) error { return nil },
		VerifyAccount: func(context.Context, Account) error { return nil },
		WithAdmission: func(_ context.Context, _ RunRequest, run func(context.Context) error) error {
			late = run
			return nil
		},
	}
	if _, err := r.RunVerified(ctx, req, ports, func(Event) error { return nil }); !errors.Is(err, ErrRunDenied) {
		t.Fatalf("missing effect: %v", err)
	}
	if err := late(ctx); !errors.Is(err, ErrRunDenied) || a.calls != 0 {
		t.Fatalf("late effect: %v calls=%d", err, a.calls)
	}
	failure := errors.New("emission failed")
	ports.WithAdmission = func(ctx context.Context, _ RunRequest, run func(context.Context) error) error {
		if err := run(ctx); !errors.Is(err, failure) {
			t.Fatalf("first effect: %v", err)
		}
		if err := run(ctx); !errors.Is(err, ErrRunDenied) {
			t.Fatalf("duplicate effect: %v", err)
		}
		return nil
	}
	if _, err := r.RunVerified(ctx, req, ports, func(Event) error { return failure }); !errors.Is(err, failure) || a.calls != 1 {
		t.Fatalf("effect error lost: %v calls=%d", err, a.calls)
	}
}
