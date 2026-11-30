//go:build windows

package process

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// processQueryLimitedInformation is PROCESS_QUERY_LIMITED_INFORMATION.
const processQueryLimitedInformation = 0x1000

// stillActive is STILL_ACTIVE: a handle whose exit code keeps this value
// belongs to a running process.
const stillActive = 259

// childNamed returns the pid of a child of parent whose executable is name.
func childNamed(parent uint32, name string) uint32 {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer syscall.CloseHandle(snapshot)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		if entry.ParentProcessID != parent || entry.ProcessID == parent {
			continue
		}
		if strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), name) {
			return entry.ProcessID
		}
	}
	return 0
}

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

// TestRunWithOptionsProcessGroupKillsDescendants proves that a canceled run
// takes the processes spawned by the CLI down with it through the job object.
func TestRunWithOptionsProcessGroupKillsDescendants(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	launched := make(chan *exec.Cmd, 1)
	launch := func(ctx context.Context) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, "cmd.exe", "/c", "ping -n 30 127.0.0.1")
		launched <- cmd
		return cmd, nil
	}

	var child uint32
	go func() {
		cmd := <-launched
		pid, ok := waitStarted(cmd, 15*time.Second)
		if !ok {
			cancel()
			return
		}
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if found := childNamed(pid, "PING.EXE"); found != 0 {
				child = found
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()

	_, err := RunWithOptions(ctx, launch, "prompt", &fakeDecoder{}, Options{ProcessGroup: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if child == 0 {
		t.Fatal("the CLI did not spawn a child to observe")
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if processGone(int(child)) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the descendant process %d survived the canceled run", child)
}
