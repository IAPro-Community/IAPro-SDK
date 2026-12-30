//go:build !windows

// SPDX-License-Identifier: MIT

package ospty

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"
)

type unixSession struct {
	cmd      *exec.Cmd
	ptmx     *os.File
	exited   bool
	mu       sync.Mutex
	closed   bool
	waitOnce sync.Once
	exitCode int
	waitErr  error
}

func startPlatform(ctx context.Context, path string, opts Options) (Session, error) {
	cols, rows := opts.normalizedSize()
	cmd := exec.CommandContext(ctx, path, opts.Args...)
	cmd.Dir = opts.Dir
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	if len(opts.ExtraFiles) > 0 {
		cmd.ExtraFiles = opts.ExtraFiles
	}
	return startUnix(cmd, &pty.Winsize{Rows: rows, Cols: cols}, pty.Open)
}

func startUnix(cmd *exec.Cmd, size *pty.Winsize, open func() (*os.File, *os.File, error)) (Session, error) {
	ptmx, tty, err := open()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer tty.Close()
	if err := pty.Setsize(ptmx, size); err != nil {
		_ = ptmx.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	s := &unixSession{cmd: cmd, ptmx: ptmx}
	// CommandContext starts its watcher inside Start. Configure it first.
	cmd.Cancel = s.KillTree
	if err := cmd.Start(); err != nil {
		_ = ptmx.Close()
		return nil, err
	}
	return s, nil
}

func (s *unixSession) PID() int { return s.cmd.Process.Pid }

func (s *unixSession) Signal(signal os.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.exited {
		return ErrClosed
	}
	sig, ok := signal.(syscall.Signal)
	if !ok || sig <= 0 {
		return errors.ErrUnsupported
	}
	return syscall.Kill(-s.PID(), sig)
}

func (s *unixSession) Read(p []byte) (int, error)  { return s.ptmx.Read(p) }
func (s *unixSession) Write(p []byte) (int, error) { return s.ptmx.Write(p) }

func (s *unixSession) Resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.exited {
		return ErrClosed
	}
	if cols == 0 {
		cols = defaultCols
	}
	if rows == 0 {
		rows = defaultRows
	}
	return pty.Setsize(s.ptmx, &pty.Winsize{Rows: rows, Cols: cols})
}

// KillTree sends two passes of SIGKILL to the process group leader, its
// process group, and every process in its session or descendant tree so
// background jobs forked during the first pass are terminated.
func (s *unixSession) KillTree() error {
	pid := s.PID()
	if pid <= 0 {
		return nil
	}
	self := os.Getpid()
	var lastErr error
	for pass := 0; pass < 2; pass++ {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			lastErr = err
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			lastErr = err
		}
		for _, pid := range relatedProcesses(pid) {
			if pid > 1 && pid != self {
				if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
					lastErr = err
				}
			}
		}
	}
	return lastErr
}

func (s *unixSession) Wait() (int, error) {
	s.waitOnce.Do(func() {
		err := s.cmd.Wait()
		s.mu.Lock()
		s.exited = true
		s.mu.Unlock()
		s.waitErr = err
		if s.cmd.ProcessState != nil {
			s.exitCode = s.cmd.ProcessState.ExitCode()
		} else if err != nil {
			s.exitCode = -1
		}
	})
	return s.exitCode, s.waitErr
}

func (s *unixSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	_ = s.KillTree()
	err := s.ptmx.Close()
	_, _ = s.Wait()
	return err
}
