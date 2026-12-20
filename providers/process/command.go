package process

import (
	"errors"
	"os/exec"
)

// Command owns a started subprocess and its optional descendant cleanup. Like
// exec.Cmd, it has one owner: call Wait exactly once and do not copy it after
// beginning that use. The caller retains responsibility for its authorized
// context, environment, arguments, working directory and I/O configuration.
// Process groups manage lifecycle; they are not a security sandbox.
type Command struct {
	cmd     *exec.Cmd
	grouped bool
}

// Start starts an unstarted command with the caller's I/O unchanged. When
// requested, group setup precedes Start and arming follows Start in this same
// goroutine. A setup/Start/arm failure is cleaned up before returning; a caller
// must not call Wait after a failed Start. Supported arm failures occur before
// the suspended CLI can execute, preserving ErrNotDispatched semantics.
func Start(cmd *exec.Cmd, opts Options) (Command, error) {
	if cmd == nil {
		return Command{}, errors.Join(ErrNotDispatched, ErrLaunch)
	}
	if cmd.Process != nil {
		// An externally started command cannot certify absence of dispatch.
		return Command{}, ErrLaunch
	}
	if opts.ProcessGroup {
		if err := configureProcessGroup(cmd); err != nil {
			releaseProcessGroup(cmd)
			return Command{}, errors.Join(ErrNotDispatched, err)
		}
	}
	if err := cmd.Start(); err != nil {
		if opts.ProcessGroup {
			releaseProcessGroup(cmd)
		}
		return Command{}, errors.Join(ErrNotDispatched, ErrLaunch)
	}
	if opts.ProcessGroup {
		if err := armProcessGroup(cmd); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			releaseProcessGroup(cmd)
			return Command{}, errors.Join(ErrNotDispatched, err)
		}
	}
	return Command{cmd: cmd, grouped: opts.ProcessGroup}, nil
}

// Wait reaps the started process and releases group resources only after the
// cancellation callback has finished. It preserves the actual exit error;
// failure after execution is never reclassified as ErrNotDispatched.
func (c *Command) Wait() error {
	if c.cmd == nil {
		return ErrLaunch
	}
	if c.grouped {
		defer releaseProcessGroup(c.cmd)
	}
	return c.cmd.Wait()
}
