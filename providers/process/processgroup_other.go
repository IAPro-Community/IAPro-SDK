//go:build !unix && !windows

package process

import (
	"errors"
	"os/exec"
)

var errUnsupportedProcessGroup = errors.New("process: descendant cleanup unsupported on this platform")

// Requested descendant cleanup cannot silently become direct-child cleanup.
// Options{} still leaves the host's command behavior unchanged.
func configureProcessGroup(cmd *exec.Cmd) error { return errUnsupportedProcessGroup }

// armProcessGroup has nothing to arm on these platforms.
func armProcessGroup(cmd *exec.Cmd) error { return nil }

// releaseProcessGroup has no external handle to close on these platforms.
func releaseProcessGroup(cmd *exec.Cmd) {}
