//go:build unix

package process

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// processAlive reports whether pid still runs. A zombie is already dead: it
// only waits for the init process to reap it.
func processAlive(pid int) bool {
	if runtime.GOOS == "linux" {
		raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		if idx := bytes.LastIndexByte(raw, ')'); idx >= 0 {
			fields := strings.Fields(string(raw[idx+1:]))
			if len(fields) > 0 && fields[0] == "Z" {
				return false
			}
		}
		return true
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// TestRunWithOptionsProcessGroupKillsDescendants proves that a canceled run
// takes the processes spawned by the CLI down with it. The host may run
// commands of its own, so leaving them alive would break the execution
// boundary the option exists to protect.
func TestRunWithOptionsProcessGroupKillsDescendants(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := "sleep 60 & echo $! > '" + pidFile + "'; wait"

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := RunWithOptions(ctx, func(ctx context.Context) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "/bin/sh", "-c", script), nil
	}, "prompt", &fakeDecoder{}, Options{ProcessGroup: true})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the CLI did not record its child pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("child pid = %q: %v", raw, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the descendant process %d survived the canceled run", pid)
}
