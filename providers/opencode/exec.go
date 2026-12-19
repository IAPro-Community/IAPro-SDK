// SPDX-License-Identifier: MIT

package opencode

import (
	"context"
	"errors"

	"github.com/IAPro-Community/IAPro-SDK/providers"
	parser "github.com/IAPro-Community/IAPro-SDK/providers/parsers/opencode"
	"github.com/IAPro-Community/IAPro-SDK/providers/process"
)

var ErrTerminalUnverified = errors.New("OpenCode session completion unverified")

// VerifyTerminal is a trusted host port. It must verify the fresh session was
// created for the authorized account/workspace and reached a successful
// terminal state, including delegated work and process quiescence.
type VerifyTerminal func(context.Context, string) error

// RunFreshExec runs a host-authorized single-shot JSONL invocation. The host
// must pin the verified CLI version, isolate server/config/credentials, disable
// attach/resume/share and enforce permissions and budget before launching.
// The prompt is sent through stdin. No fallback, retry or resume is implied.
func RunFreshExec(ctx context.Context, launch process.Launch, prompt string, verify VerifyTerminal, emit func(providers.Event) error) (providers.RunResult, error) {
	if verify == nil {
		return providers.RunResult{}, errors.Join(process.ErrNotDispatched, ErrTerminalUnverified)
	}
	result, err := process.RunWithOptions(ctx, launch, prompt, parser.NewExecDecoder(emit), process.Options{ProcessGroup: true})
	if err != nil {
		return result, err
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err := verify(ctx, result.SessionID); err != nil {
		return result, ErrTerminalUnverified
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	return result, nil
}
