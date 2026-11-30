//go:build !unix && !windows

package process

import "os/exec"

// configureProcessGroup keeps the package buildable on platforms without a
// POSIX process group or a Windows job object. Cancellation keeps the default
// behavior of the host's command; descendants are the host's responsibility
// there.
func configureProcessGroup(cmd *exec.Cmd) {}
