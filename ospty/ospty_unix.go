//go:build !windows

// SPDX-License-Identifier: MIT

package ospty

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"
)

type unixSession struct {
	cmd      *exec.Cmd
	ptmx     *os.File
	pid      int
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
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		return nil, err
	}
	s := &unixSession{
		cmd:  cmd,
		ptmx: ptmx,
		pid:  cmd.Process.Pid,
	}
	cmd.Cancel = func() error {
		return s.KillTree()
	}
	return s, nil
}

func (s *unixSession) PID() int { return s.pid }

func (s *unixSession) Read(p []byte) (int, error)  { return s.ptmx.Read(p) }
func (s *unixSession) Write(p []byte) (int, error) { return s.ptmx.Write(p) }

func (s *unixSession) Resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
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
	if s.pid <= 0 {
		return nil
	}
	self := os.Getpid()
	var lastErr error
	for pass := 0; pass < 2; pass++ {
		if err := syscall.Kill(-s.pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			lastErr = err
		}
		if err := syscall.Kill(s.pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			lastErr = err
		}
		for _, pid := range relatedProcesses(s.pid) {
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
