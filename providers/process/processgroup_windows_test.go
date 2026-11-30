//go:build windows

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// processQueryLimitedInformation is PROCESS_QUERY_LIMITED_INFORMATION.
const processQueryLimitedInformation = 0x1000

// stillActive is STILL_ACTIVE: a handle whose exit code keeps this value
// belongs to a running process.
const stillActive = 259

// processGone reports whether pid already exited.
func processGone(pid int) bool {
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return true
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	return code != stillActive
}

// terminateTree kills pid and everything below it. It only appears in tests:
// the production path kills the tree through the job object.
func terminateTree(pid int) {
	if pid <= 0 {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

// descendantLaunch returns the launch function of a CLI that starts one
// long-lived child and records its pid in a file. The pid comes from the file,
// never from cmd.Process: the SDK publishes that field inside Start, so
// reading it from the test goroutine would be a data race.
//
// The child writes nothing, so it does not inherit a pipe that the test closes
// when the CLI dies. That keeps the negative control honest: a surviving child
// must survive because of the process tree, not because of a broken pipe.
func descendantLaunch(t *testing.T, pidFile string) Launch {
	t.Helper()
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe is not available to create an observable descendant")
	}
	script := "$p = Start-Process -FilePath cmd.exe -NoNewWindow -PassThru " +
		"-ArgumentList '/c','ping -n 30 127.0.0.1 > NUL'; " +
		"$p.Id | Out-File -Encoding ascii -FilePath '" + pidFile + "'; " +
		"$p.WaitForExit()"
	return func(ctx context.Context) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", script), nil
	}
}

// waitChildPID reads the pid file the CLI writes, or 0 on timeout.
func waitChildPID(pidFile string, timeout time.Duration) int {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0
}

// runCanceledByDescendant runs one turn and cancels it as soon as the CLI
// records the pid of the process it spawned.
func runCanceledByDescendant(t *testing.T, opts Options) (int, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pidFile := filepath.Join(t.TempDir(), "child.pid")

	childPID := make(chan int, 1)
	go func() {
		pid := waitChildPID(pidFile, 20*time.Second)
		childPID <- pid
		cancel()
	}()

	_, err := RunWithOptions(ctx, descendantLaunch(t, pidFile), "prompt", &fakeDecoder{}, opts)
	pid := <-childPID
	if pid != 0 {
		t.Cleanup(func() { terminateTree(pid) })
	}
	return pid, err
}

// TestRunWithOptionsProcessGroupKillsDescendants proves that the production
// path (Start suspended, assign to the job, resume, wait) takes the processes
// spawned by the CLI down with it.
func TestRunWithOptionsProcessGroupKillsDescendants(t *testing.T) {
	pid, err := runCanceledByDescendant(t, Options{ProcessGroup: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if pid == 0 {
		t.Fatal("the CLI did not record the pid of its child")
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if processGone(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the descendant process %d survived the canceled run", pid)
}

// TestRunWithoutProcessGroupLeavesDescendant is the negative control: without
// the option the CLI dies alone and the process it spawned keeps running, so
// the assertion of the test above is not vacuous.
func TestRunWithoutProcessGroupLeavesDescendant(t *testing.T) {
	pid, err := runCanceledByDescendant(t, Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if pid == 0 {
		t.Fatal("the CLI did not record the pid of its child")
	}
	// The descendant must outlive the direct child, otherwise the control
	// would not prove that the process group is what kills the tree.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if processGone(pid) {
			t.Fatalf("the descendant %d died with the direct child; the control proves nothing", pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
