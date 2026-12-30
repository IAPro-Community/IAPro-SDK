// SPDX-License-Identifier: MIT

// Package ospty provides a minimal cross-platform OS PTY/ConPTY process
// lifecycle primitive. Product hosts own WebSockets, scrollback, command
// authorization, environment allowlisting, and session management.
package ospty

import (
	"context"
	"errors"
	"io"
	"os"
)

const (
	defaultCols uint16 = 80
	defaultRows uint16 = 24
)

var (
	// ErrUnavailable identifies a PTY allocation failure before process creation.
	// Hosts may choose a fallback only when errors.Is reports this sentinel.
	ErrUnavailable    = errors.New("ospty: pseudo-terminal unavailable")
	ErrInvalidCommand = errors.New("ospty: executable path must be non-empty")
	ErrClosed         = errors.New("ospty: session closed")
)

// Options configures a single PTY-backed subprocess.
// Env must already be filtered by the host (e.g. via runtime.AllowEnvironment).
// ExtraFiles specifies additional open files to be inherited by the child on
// Unix starting at file descriptor 3 (matching os/exec.Cmd.ExtraFiles). Windows
// rejects non-empty ExtraFiles with errors.ErrUnsupported.
type Options struct {
	Args       []string
	Env        []string
	Dir        string
	ExtraFiles []*os.File
	Cols       uint16
	Rows       uint16
}

func (o Options) normalizedSize() (cols, rows uint16) {
	cols, rows = o.Cols, o.Rows
	if cols == 0 {
		cols = defaultCols
	}
	if rows == 0 {
		rows = defaultRows
	}
	return cols, rows
}

// Signaler is an optional Session capability. Unix sends a signal to the
// initial process group. ConPTY translates os.Interrupt into a Ctrl+C input
// byte. Unsupported signals return errors.ErrUnsupported.
type Signaler interface {
	Signal(os.Signal) error
}

// Session represents a live OS PTY/ConPTY subprocess.
type Session interface {
	io.ReadWriteCloser
	PID() int
	Resize(cols, rows uint16) error
	Wait() (int, error)
	KillTree() error
}

// Start launches path inside a new pseudo-terminal and returns its Session.
// On Windows, the child is created with CREATE_SUSPENDED, assigned to a
// kill-on-close Job Object (ABI-safe 32/64-bit struct size), and only then
// resumed so early children cannot escape containment.
func Start(ctx context.Context, path string, opts Options) (Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == "" {
		return nil, ErrInvalidCommand
	}
	return startPlatform(ctx, path, opts)
}
