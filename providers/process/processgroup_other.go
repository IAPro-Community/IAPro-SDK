//go:build !unix && !windows

package process

import "os/exec"

// configureProcessGroup keeps the package buildable on platforms without a
// POSIX process group or a Windows job object. Cancellation keeps the default
// behavior of the host's command; descendants are the host's responsibility
// there.
func configureProcessGroup(cmd *exec.Cmd) {}

// armProcessGroup has nothing to arm on these platforms.
func armProcessGroup(cmd *exec.Cmd) error { return nil }

// releaseProcessGroup has no external handle to close on these platforms.
func releaseProcessGroup(cmd *exec.Cmd) {}
