// SPDX-License-Identifier: MIT

package providers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/internal/admission"
)

var (
	ErrProfileConflict = errors.New("profile revision conflict")
	ErrProfileDenied   = errors.New("profile operation denied")
	ErrProfileEvidence = errors.New("profile authentication evidence unavailable")
	ErrProfileAuth     = errors.New("profile authentication operation failed")
)

type ProfileState string

const (
	ProfileUnverified    ProfileState = "UNVERIFIED"
	ProfileSignedOut     ProfileState = "SIGNED_OUT"
	ProfileAuthenticated ProfileState = "AUTHENTICATED"
)

// ProfileRecord is host-owned metadata. Authenticated is only a last observed
// state, never sufficient for dispatch. No credential or session is stored here.
type ProfileRecord struct {
	Ref      ProfileRef
	Label    string
	Enabled  bool
	State    ProfileState
	Revision uint64
	Observed time.Time
}

// ProfileStore must enforce owner/provider/ID and label uniqueness atomically.
// CAS must compare the revision and exact immutable ref. No external effects
// (login, logout, credential writes) may occur inside these persistence methods.
type ProfileStore interface {
	Create(context.Context, ProfileRecord) error
	Load(context.Context, ProfileRef) (ProfileRecord, error)
	List(context.Context, string, string) ([]ProfileRecord, error)
	CompareAndSwap(context.Context, ProfileRecord, ProfileRecord) (bool, error)
}

type ProfileOperation string

const (
	ProfileCreate  ProfileOperation = "CREATE"
	ProfileRead    ProfileOperation = "READ"
	ProfileList    ProfileOperation = "LIST"
	ProfileEdit    ProfileOperation = "EDIT"
	ProfileEnable  ProfileOperation = "ENABLE"
	ProfileDisable ProfileOperation = "DISABLE"
	ProfileLogin   ProfileOperation = "LOGIN"
	ProfileLogout  ProfileOperation = "LOGOUT"
	ProfileInspect ProfileOperation = "INSPECT"
)

// ProfileEvidence comes from an independently verified provider adapter.
// A local account hint or successful CLI command is not sufficient evidence.
type ProfileEvidence struct {
	Ref           ProfileRef
	Account       Account
	Authenticated bool
	ObservedAt    time.Time
}

// ProfilePorts are trusted, authorized host integrations. WithExclusive must
// exclude other edits/auth and provider dispatch, including physical aliases.
// It must retain a fence on ambiguous external effects; it may not infer
// quiescence from an expired TTL. The callback executes synchronously once.
type ProfilePorts struct {
	Store          ProfileStore
	Authorize      func(context.Context, ProfileRef, ProfileOperation) error
	ValidateLabel  func(string, string) error
	WithExclusive  func(context.Context, ProfileRef, func(context.Context) error) error
	Lifecycle      func(string) (AccountLifecycle, bool)
	Verify         func(context.Context, ProfileRef) (ProfileEvidence, error)
	Now            func() time.Time
	EvidenceMaxAge time.Duration
}

type ProfileService struct {
	ports ProfilePorts
}

func NewProfileService(ports ProfilePorts) (*ProfileService, error) {
	if ports.Store == nil || ports.Authorize == nil || ports.ValidateLabel == nil ||
		ports.WithExclusive == nil || ports.Lifecycle == nil || ports.Verify == nil ||
		ports.Now == nil || ports.EvidenceMaxAge <= 0 {
		return nil, errors.New("profile service requires trusted host ports")
	}
	return &ProfileService{ports: ports}, nil
}

func validProfileRef(ref ProfileRef, list bool) bool {
	return strings.TrimSpace(ref.OwnerID) != "" && ref.ProviderID != "" &&
		ref.ProviderID == NormalizeID(ref.ProviderID) &&
		((list && ref.ProfileID == "") || (!list && strings.TrimSpace(ref.ProfileID) != ""))
}

func (s *ProfileService) authorize(ctx context.Context, ref ProfileRef, op ProfileOperation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validProfileRef(ref, op == ProfileList) || s.ports.Authorize(ctx, ref, op) != nil {
		return ErrProfileDenied
	}
	return ctx.Err()
}

func validRecord(r ProfileRecord, ref ProfileRef) bool {
	if r.Ref != ref || r.Revision == 0 || strings.TrimSpace(r.Label) == "" {
		return false
	}
	switch r.State {
	case ProfileUnverified, ProfileSignedOut, ProfileAuthenticated:
		return true
	default:
		return false
	}
}

func (s *ProfileService) load(ctx context.Context, ref ProfileRef) (ProfileRecord, error) {
	r, err := s.ports.Store.Load(ctx, ref)
	if err != nil {
		return ProfileRecord{}, err
	}
	if !validRecord(r, ref) {
		return ProfileRecord{}, ErrProfileEvidence
	}
	return r, nil
}

func (s *ProfileService) Create(ctx context.Context, ref ProfileRef, label string) (ProfileRecord, error) {
	if err := s.authorize(ctx, ref, ProfileCreate); err != nil {
		return ProfileRecord{}, err
	}
	if strings.TrimSpace(label) == "" || s.ports.ValidateLabel(ref.ProviderID, label) != nil {
		return ProfileRecord{}, ErrProfileDenied
	}
	r := ProfileRecord{Ref: ref, Label: label, Enabled: true, State: ProfileUnverified, Revision: 1}
	if err := ctx.Err(); err != nil {
		return ProfileRecord{}, err
	}
	if err := s.ports.Store.Create(ctx, r); err != nil {
		return ProfileRecord{}, err
	}
	return r, nil
}

func (s *ProfileService) Get(ctx context.Context, ref ProfileRef) (ProfileRecord, error) {
	if err := s.authorize(ctx, ref, ProfileRead); err != nil {
		return ProfileRecord{}, err
	}
	return s.load(ctx, ref)
}

// List never probes, logs in, imports, deletes or merges accounts.
func (s *ProfileService) List(ctx context.Context, owner, provider string) ([]ProfileRecord, error) {
	ref := ProfileRef{OwnerID: owner, ProviderID: provider}
	if err := s.authorize(ctx, ref, ProfileList); err != nil {
		return nil, err
	}
	records, err := s.ports.Store.List(ctx, owner, provider)
	if err != nil {
		return nil, err
	}
	out := make([]ProfileRecord, 0, len(records))
	seen := make(map[ProfileRef]bool, len(records))
	for _, r := range records {
		if r.Ref.OwnerID != owner || r.Ref.ProviderID != provider ||
			!validProfileRef(r.Ref, false) || !validRecord(r, r.Ref) || seen[r.Ref] {
			return nil, ErrProfileEvidence
		}
		seen[r.Ref] = true
		if err := s.authorize(ctx, r.Ref, ProfileRead); err == nil {
			out = append(out, r)
		} else if !errors.Is(err, ErrProfileDenied) {
			return nil, err
		}
	}
	return out, nil
}

func (s *ProfileService) save(ctx context.Context, old, next ProfileRecord) (ProfileRecord, error) {
	if old.Revision == ^uint64(0) || next.Ref != old.Ref {
		return ProfileRecord{}, ErrProfileConflict
	}
	next.Revision = old.Revision + 1
	ok, err := s.ports.Store.CompareAndSwap(ctx, old, next)
	if err != nil {
		return ProfileRecord{}, err
	}
	if !ok {
		return ProfileRecord{}, ErrProfileConflict
	}
	return next, nil
}

func (s *ProfileService) mutate(ctx context.Context, ref ProfileRef, revision uint64, op ProfileOperation, change func(context.Context, ProfileRecord) (ProfileRecord, error)) (ProfileRecord, error) {
	if revision == 0 {
		return ProfileRecord{}, ErrProfileConflict
	}
	if err := s.authorize(ctx, ref, op); err != nil {
		return ProfileRecord{}, err
	}
	var out ProfileRecord
	err := admission.Run(ErrProfileDenied, func(callback func(context.Context) error) error {
		return s.ports.WithExclusive(ctx, ref, callback)
	}, func(locked context.Context) error {
		if err := s.authorize(locked, ref, op); err != nil {
			return err
		}
		old, err := s.load(locked, ref)
		if err != nil {
			return err
		}
		if old.Revision != revision {
			return ErrProfileConflict
		}
		out, err = change(locked, old)
		return err
	})
	if err != nil {
		return ProfileRecord{}, err
	}
	if !validRecord(out, ref) {
		return ProfileRecord{}, ErrProfileEvidence
	}
	return out, nil
}

func (s *ProfileService) Rename(ctx context.Context, ref ProfileRef, revision uint64, label string) (ProfileRecord, error) {
	return s.mutate(ctx, ref, revision, ProfileEdit, func(ctx context.Context, old ProfileRecord) (ProfileRecord, error) {
		if strings.TrimSpace(label) == "" || s.ports.ValidateLabel(ref.ProviderID, label) != nil {
			return ProfileRecord{}, ErrProfileDenied
		}
		next := old
		next.Label = label
		return s.save(ctx, old, next)
	})
}

func (s *ProfileService) SetEnabled(ctx context.Context, ref ProfileRef, revision uint64, enabled bool) (ProfileRecord, error) {
	op := ProfileDisable
	if enabled {
		op = ProfileEnable
	}
	return s.mutate(ctx, ref, revision, op, func(ctx context.Context, old ProfileRecord) (ProfileRecord, error) {
		next := old
		next.Enabled, next.State, next.Observed = enabled, ProfileUnverified, time.Time{}
		return s.save(ctx, old, next)
	})
}

func (s *ProfileService) observe(ctx context.Context, old ProfileRecord) (ProfileRecord, error) {
	e, err := s.ports.Verify(ctx, old.Ref)
	now := s.ports.Now()
	if err != nil || ctx.Err() != nil || e.Ref != old.Ref || e.ObservedAt.IsZero() ||
		e.ObservedAt.After(now) || now.Sub(e.ObservedAt) >= s.ports.EvidenceMaxAge {
		return ProfileRecord{}, ErrProfileEvidence
	}
	next := old
	next.State, next.Observed = ProfileSignedOut, e.ObservedAt
	if e.Authenticated {
		a := e.Account
		if a.Validate() != nil || a.OwnerID != old.Ref.OwnerID ||
			a.Scope.ProviderID != old.Ref.ProviderID || a.Scope.ProfileID != old.Ref.ProfileID {
			return ProfileRecord{}, ErrProfileEvidence
		}
		next.State = ProfileAuthenticated
	}
	return s.save(ctx, old, next)
}

// Refresh invalidates the previous read model before probing. Failed probes
// cannot leave a stale authenticated projection behind.
func (s *ProfileService) Refresh(ctx context.Context, ref ProfileRef, revision uint64) (ProfileRecord, error) {
	return s.mutate(ctx, ref, revision, ProfileInspect, func(ctx context.Context, old ProfileRecord) (ProfileRecord, error) {
		if !old.Enabled {
			return ProfileRecord{}, ErrProfileDenied
		}
		next := old
		next.State, next.Observed = ProfileUnverified, time.Time{}
		pending, err := s.save(ctx, old, next)
		if err != nil {
			return ProfileRecord{}, err
		}
		return s.observe(ctx, pending)
	})
}

// Authenticate runs an explicitly authorized login/logout once, never from
// discovery. Persist UNVERIFIED before touching credentials. A failed command,
// canceled verification, or failed final CAS leaves no stale auth evidence.
func (s *ProfileService) Authenticate(ctx context.Context, ref ProfileRef, revision uint64, action AuthAction) (ProfileRecord, error) {
	var op ProfileOperation
	switch action {
	case AuthLogin:
		op = ProfileLogin
	case AuthLogout:
		op = ProfileLogout
	default:
		return ProfileRecord{}, ErrProfileDenied
	}
	return s.mutate(ctx, ref, revision, op, func(ctx context.Context, old ProfileRecord) (ProfileRecord, error) {
		if !old.Enabled && action == AuthLogin {
			return ProfileRecord{}, ErrProfileDenied
		}
		lifecycle, ok := s.ports.Lifecycle(ref.ProviderID)
		if !ok || lifecycle == nil {
			return ProfileRecord{}, ErrUnsupported
		}
		next := old
		next.State, next.Observed = ProfileUnverified, time.Time{}
		pending, err := s.save(ctx, old, next)
		if err != nil {
			return ProfileRecord{}, err
		}
		err = ExecuteAuth(ctx, ref, action, func(ctx context.Context, ref ProfileRef, _ AuthAction) error {
			return s.authorize(ctx, ref, op)
		}, lifecycle)
		if err != nil {
			return ProfileRecord{}, ErrProfileAuth
		}
		out, err := s.observe(ctx, pending)
		if err != nil {
			return ProfileRecord{}, err
		}
		if (action == AuthLogin && out.State != ProfileAuthenticated) ||
			(action == AuthLogout && out.State != ProfileSignedOut) {
			return ProfileRecord{}, ErrProfileEvidence
		}
		return out, nil
	})
}
