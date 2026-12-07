// SPDX-License-Identifier: MIT

package providers

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

type profileFixtureStore struct {
	mu      sync.Mutex
	records map[ProfileRef]ProfileRecord
	failCAS bool
}

func (s *profileFixtureStore) Create(_ context.Context, r ProfileRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.records[r.Ref]; exists {
		return ErrProfileConflict
	}
	s.records[r.Ref] = r
	return nil
}

func (s *profileFixtureStore) Load(_ context.Context, ref ProfileRef) (ProfileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[ref]
	if !ok {
		return ProfileRecord{}, ErrProfileEvidence
	}
	return r, nil
}

func (s *profileFixtureStore) List(_ context.Context, owner, provider string) ([]ProfileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ProfileRecord
	for ref, r := range s.records {
		if ref.OwnerID == owner && ref.ProviderID == provider {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *profileFixtureStore) CompareAndSwap(_ context.Context, old, next ProfileRecord) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failCAS || s.records[old.Ref] != old {
		return false, nil
	}
	s.records[old.Ref] = next
	return true, nil
}

type profileFixtureAuth struct {
	calls int
	run   func() error
}

func (a *profileFixtureAuth) Login(context.Context, ProfileRef) error {
	a.calls++
	return a.run()
}

func (a *profileFixtureAuth) Logout(ctx context.Context, ref ProfileRef) error {
	return a.Login(ctx, ref)
}

func TestProfileServiceLifecycleAndFailureBoundaries(t *testing.T) {
	ctx := context.Background()
	ref := ProfileRef{OwnerID: "owner", ProviderID: "codex", ProfileID: "profile"}
	now := time.Now()
	store := &profileFixtureStore{records: make(map[ProfileRef]ProfileRecord)}
	auth := &profileFixtureAuth{}
	evidence := ProfileEvidence{Ref: ref, ObservedAt: now, Authenticated: true,
		Account: Account{OwnerID: ref.OwnerID, Scope: model.AccountScope{
			ProviderID: ref.ProviderID, ProfileID: ref.ProfileID, AccountID: "fixture", IdentityVersion: "one",
		}}}
	var gate sync.Mutex
	probes := 0
	s, err := NewProfileService(ProfilePorts{
		Store: store, Now: func() time.Time { return now }, EvidenceMaxAge: time.Minute,
		Authorize: func(_ context.Context, r ProfileRef, _ ProfileOperation) error {
			if r.OwnerID != ref.OwnerID {
				return ErrProfileDenied
			}
			return nil
		},
		ValidateLabel: func(_, label string) error {
			if !ValidPortableLabel(label) {
				return ErrProfileDenied
			}
			return nil
		},
		WithExclusive: func(ctx context.Context, _ ProfileRef, fn func(context.Context) error) error {
			gate.Lock()
			defer gate.Unlock()
			return fn(ctx)
		},
		Lifecycle: func(string) (AccountLifecycle, bool) { return auth, true },
		Verify: func(context.Context, ProfileRef) (ProfileEvidence, error) {
			probes++
			return evidence, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Create(ctx, ref, "work")
	if err != nil || r.State != ProfileUnverified || r.Revision != 1 {
		t.Fatal(r, err)
	}
	if _, err := s.List(ctx, ref.OwnerID, ref.ProviderID); err != nil || probes != 0 || auth.calls != 0 {
		t.Fatal("passive discovery caused external operation")
	}
	auth.run = func() error {
		current, _ := store.Load(ctx, ref)
		if current.State != ProfileUnverified || current.Revision <= r.Revision {
			t.Fatal("external auth started before invalidating stored evidence")
		}
		return nil
	}
	r, err = s.Authenticate(ctx, ref, r.Revision, AuthLogin)
	if err != nil || r.State != ProfileAuthenticated || auth.calls != 1 {
		t.Fatal(r, err)
	}
	if _, err := s.Rename(ctx, ref, 1, "new"); !errors.Is(err, ErrProfileConflict) {
		t.Fatal("stale write accepted")
	}
	foreign := ref
	foreign.OwnerID = "other"
	if _, err := s.Authenticate(ctx, foreign, r.Revision, AuthLogin); !errors.Is(err, ErrProfileDenied) || auth.calls != 1 {
		t.Fatal("cross-owner auth permitted")
	}
	store.failCAS = true
	if _, err := s.Authenticate(ctx, ref, r.Revision, AuthLogout); !errors.Is(err, ErrProfileConflict) || auth.calls != 1 {
		t.Fatal("external action despite failed persistence")
	}
	store.failCAS = false
	auth.run = func() error { return errors.New("private diagnostic") }
	if _, err := s.Authenticate(ctx, ref, r.Revision, AuthLogout); !errors.Is(err, ErrProfileAuth) || err.Error() == "private diagnostic" {
		t.Fatal("auth error not sanitized")
	}
	r, _ = s.Get(ctx, ref)
	if r.State != ProfileUnverified {
		t.Fatal("stale auth survived ambiguous logout")
	}
	evidence.Account.Scope.ProfileID = "foreign"
	if _, err := s.Refresh(ctx, ref, r.Revision); !errors.Is(err, ErrProfileEvidence) {
		t.Fatal("foreign identity accepted")
	}
	r, _ = s.Get(ctx, ref)
	r, err = s.SetEnabled(ctx, ref, r.Revision, false)
	if err != nil || r.Enabled || r.State != ProfileUnverified {
		t.Fatal(r, err)
	}
	if _, err := s.Authenticate(ctx, ref, r.Revision, AuthLogin); !errors.Is(err, ErrProfileDenied) {
		t.Fatal("disabled profile allowed login")
	}
}

func TestProfileMutationAdmissionIsSingleUse(t *testing.T) {
	ctx := context.Background()
	ref := ProfileRef{OwnerID: "owner", ProviderID: "codex", ProfileID: "profile"}
	store := &profileFixtureStore{records: make(map[ProfileRef]ProfileRecord)}
	auth := &profileFixtureAuth{run: func() error { return nil }}
	var late func(context.Context) error
	s, err := NewProfileService(ProfilePorts{
		Store: store, Now: time.Now, EvidenceMaxAge: time.Minute,
		Authorize:     func(context.Context, ProfileRef, ProfileOperation) error { return nil },
		ValidateLabel: func(string, string) error { return nil },
		WithExclusive: func(_ context.Context, _ ProfileRef, fn func(context.Context) error) error {
			late = fn
			return nil
		},
		Lifecycle: func(string) (AccountLifecycle, bool) { return auth, true },
		Verify: func(context.Context, ProfileRef) (ProfileEvidence, error) {
			return ProfileEvidence{}, ErrProfileEvidence
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Create(ctx, ref, "work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, ref, r.Revision, AuthLogin); !errors.Is(err, ErrProfileDenied) {
		t.Fatalf("missing admission: %v", err)
	}
	if err := late(ctx); !errors.Is(err, ErrProfileDenied) || auth.calls != 0 {
		t.Fatalf("late auth: %v calls=%d", err, auth.calls)
	}
	s.ports.WithExclusive = func(ctx context.Context, _ ProfileRef, fn func(context.Context) error) error {
		if err := fn(ctx); !errors.Is(err, ErrProfileEvidence) {
			t.Fatalf("first effect: %v", err)
		}
		if err := fn(ctx); !errors.Is(err, ErrProfileDenied) {
			t.Fatalf("duplicate effect: %v", err)
		}
		return nil
	}
	if _, err := s.Authenticate(ctx, ref, r.Revision, AuthLogin); !errors.Is(err, ErrProfileEvidence) || auth.calls != 1 {
		t.Fatalf("swallowed error: %v calls=%d", err, auth.calls)
	}
}
