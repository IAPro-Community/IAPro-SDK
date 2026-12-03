// SPDX-License-Identifier: MIT

package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/IAPro-Community/IAPro-SDK/internal/admission"
)

var ErrRunDenied = errors.New("provider run not authorized")
var ErrSessionUnverified = errors.New("provider session continuity unverified")

// SessionBinding is a host-persisted association, not a user-supplied session
// ID. This slice supports resume only within the same verified credential
// generation; reauthentication requires an explicit future continuity policy.
type SessionBinding struct {
	Account   Account
	SessionID string
}

// RuntimePorts must implement authorization (including model, workspace,
// tools and budget), durable admission and fresh verification. WithAdmission
// executes the callback synchronously at most once, holds the fence through host ledger
// finalization and retains it on ambiguous outcomes. A successful return from
// a provider process alone does not prove descendant quiescence.
type RuntimePorts struct {
	Authorize     func(context.Context, RunRequest) error
	WithAdmission func(context.Context, RunRequest, func(context.Context) error) error
	VerifyAccount func(context.Context, Account) error
	LoadSession   func(context.Context, Account, string) (SessionBinding, error)
}

// RunVerified is an opt-in common execution boundary. It uses only registered
// provider adapters and refuses a resume without verified account ownership,
// provider support and a host-persisted binding. It never retries or switches
// accounts. It does not make existing consumer paths use this boundary.
func (r *Registry) RunVerified(ctx context.Context, req RunRequest, ports RuntimePorts, emit func(Event) error) (RunResult, error) {
	return r.runVerified(ctx, req, ports, emit, false)
}

// RunVerifiedReadOnly uses the same admission, identity and budget boundary as
// RunVerified but requires a fresh session and an adapter declaring no side
// effects. The host must additionally enforce tool and disclosure policy;
// the declaration alone is not a sandbox.
func (r *Registry) RunVerifiedReadOnly(ctx context.Context, req RunRequest, ports RuntimePorts, emit func(Event) error) (RunResult, error) {
	if req.SessionID != "" {
		return RunResult{}, ErrRunDenied
	}
	return r.runVerified(ctx, req, ports, emit, true)
}

func (r *Registry) runVerified(ctx context.Context, req RunRequest, ports RuntimePorts, emit func(Event) error, readOnly bool) (RunResult, error) {
	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}
	if req.Account.Validate() != nil || strings.TrimSpace(req.RunID) == "" ||
		strings.TrimSpace(req.Model) == "" || ports.Authorize == nil ||
		ports.WithAdmission == nil || ports.VerifyAccount == nil || emit == nil {
		return RunResult{}, ErrRunDenied
	}
	if err := ports.Authorize(ctx, req); err != nil {
		return RunResult{}, ErrRunDenied
	}
	entry, ok := r.Get(req.Account.Scope.ProviderID)
	if !ok || string(entry.Adapter.ID()) != req.Account.Scope.ProviderID {
		return RunResult{}, ErrUnsupported
	}
	execution, ok := entry.Adapter.(ExecutionProvider)
	if !ok {
		return RunResult{}, ErrUnsupported
	}
	if readOnly && execution.MayHaveSideEffects() {
		return RunResult{}, ErrRunDenied
	}
	var result RunResult
	err := admission.Run(ErrRunDenied, func(callback func(context.Context) error) error {
		return ports.WithAdmission(ctx, req, callback)
	}, func(locked context.Context) error {
		if err := locked.Err(); err != nil {
			return err
		}
		if ports.Authorize(locked, req) != nil {
			return ErrRunDenied
		}
		if ports.VerifyAccount(locked, req.Account) != nil {
			return ErrIdentityMismatch
		}
		if req.SessionID != "" {
			session, ok := entry.Adapter.(SessionProvider)
			if !ok || !entry.Adapter.Capabilities().Resume || ports.LoadSession == nil {
				return ErrSessionUnverified
			}
			binding, err := ports.LoadSession(locked, req.Account, req.SessionID)
			if err != nil || binding.Account != req.Account || binding.SessionID != req.SessionID {
				return ErrSessionUnverified
			}
			ok, err = session.CanResume(locked, req.Account, req.SessionID)
			if err != nil || !ok {
				return ErrSessionUnverified
			}
		}
		if err := locked.Err(); err != nil {
			return err
		}
		if ports.VerifyAccount(locked, req.Account) != nil {
			return ErrIdentityMismatch
		}
		if err := locked.Err(); err != nil {
			return err
		}
		var err error
		result, err = execution.Run(locked, req, emit)
		return err
	})
	return result, err
}
