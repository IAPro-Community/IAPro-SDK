//go:build unix

package process

import (
	"os/exec"
	"syscall"
)

// configureProcessGroup starts the CLI in its own process group and makes
// cancellation kill the whole group. The direct child is the group leader, so
// a negative pid reaches every process the CLI spawned that inherited the
// group, including ones created after cancellation started.
func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
}
