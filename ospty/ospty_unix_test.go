//go:build !windows

// SPDX-License-Identifier: MIT

package ospty

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestUnixPTYEchoResizeAndClose(t *testing.T) {
	sess, err := Start(context.Background(), "/bin/sh", Options{
		Args: []string{"-c", "echo hello-ospty"},
		Cols: 100,
		Rows: 30,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sess.Close()
	if sess.PID() <= 0 {
		t.Fatalf("expected positive PID, got %d", sess.PID())
	}
	_ = sess.Resize(120, 40)
	buf := make([]byte, 4096)
	var out strings.Builder
	for {
		n, rerr := sess.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
		}
		if rerr == io.EOF || rerr != nil {
			break
		}
	}
	code, err := sess.Wait()
	if err != nil || code != 0 {
		t.Fatalf("Wait got (%d, %v), out=%q", code, err, out.String())
	}
	if !strings.Contains(out.String(), "hello-ospty") {
		t.Fatalf("expected hello-ospty in output, got %q", out.String())
	}
}

func TestUnavailableOnlyBeforeLaunch(t *testing.T) {
	_, err := startUnix(exec.CommandContext(context.Background(), "/bin/sh"), &pty.Winsize{}, func() (*os.File, *os.File, error) {
		return nil, nil, syscall.ENODEV
	})
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, syscall.ENODEV) {
		t.Fatalf("allocation failure: %v", err)
	}
	_, err = Start(nil, t.TempDir()+"/missing", Options{})
	if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("launch failure: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = Start(ctx, "/bin/sh", Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestUnixSignalAndCancel(t *testing.T) {
	for _, method := range []string{"signal", "cancel"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			sess, err := Start(ctx, "/bin/sleep", Options{Args: []string{"30"}})
			if err != nil {
				t.Fatal(err)
			}
			defer sess.Close()
			signaler := sess.(Signaler)
			if err := signaler.Signal(nil); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("unsupported: %v", err)
			}
			want := syscall.SIGTERM
			if method == "cancel" {
				want = syscall.SIGKILL
				cancel()
			} else if err := signaler.Signal(want); err != nil {
				t.Fatal(err)
			}
			code, err := sess.Wait()
			var exit *exec.ExitError
			if code != -1 || !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != want {
				t.Fatalf("Wait: %d, %v", code, err)
			}
			if err := signaler.Signal(os.Interrupt); !errors.Is(err, ErrClosed) {
				t.Fatalf("after exit: %v", err)
			}
		})
	}
}

func TestStartPassesExtraFilesToChild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inherited")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	sess, err := Start(context.Background(), "/bin/sh", Options{
		Args:       []string{"-c", "echo inherited >&3"},
		ExtraFiles: []*os.File{file},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sess.Close()
	if code, err := sess.Wait(); err != nil || code != 0 {
		t.Fatalf("Wait got (%d, %v)", code, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(got)) != "inherited" {
		t.Fatalf("inherited file = %q, %v", got, err)
	}
}
