//go:build windows

package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func commandOwnerFixtureCommand(t *testing.T, ctx context.Context, role, dir string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestCommandOwnerFixture$")
	cmd.Dir = dir
	cmd.Env = []string{
		"IAPRO_COMMAND_OWNER_ROLE=" + role,
		"IAPRO_COMMAND_OWNER_DIR=" + dir,
		"SystemRoot=" + os.Getenv("SystemRoot"),
	}
	return cmd
}

func commandOwnerProcessHandle(t *testing.T, pid int) syscall.Handle {
	t.Helper()
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE|syscall.PROCESS_TERMINATE|processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		t.Fatalf("open owned fixture process%d: %v", pid, err)
	}
	t.Cleanup(func() {
		// Cleanup happens only after the lifecycle assertions. A failing old
		// implementation must not leave these known fixture processes alive.
		_ = syscall.TerminateProcess(handle, 1)
		_, _ = syscall.WaitForSingleObject(handle, 5000)
		_ = syscall.CloseHandle(handle)
	})
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		t.Fatalf("query owned fixture process%d: %v", pid, err)
	}
	if code != stillActive {
		t.Fatalf("fixture process%d exited before the ownership transition: %d", pid, code)
	}
	return handle
}

func commandOwnerAssertTerminated(t *testing.T, name string, handle syscall.Handle) {
	t.Helper()
	state, err := syscall.WaitForSingleObject(handle, 5000)
	if err != nil || state != syscall.WAIT_OBJECT_0 {
		t.Fatalf("%s survived job ownership ending: wait=%d err=%v", name, state, err)
	}
}

func TestCommandWaitTerminatesRemainingWindowsDescendant(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := commandOwnerFixtureCommand(t, ctx, "cli-exit", dir)
	command, err := Start(cmd, Options{ProcessGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		cancel()
		if !waited {
			_ = command.Wait()
		}
	})
	pid := waitChildPID(filepath.Join(dir, "leaf.pid"), 10*time.Second)
	if pid == 0 {
		t.Fatal("CLI did not start its observable descendant")
	}
	leaf := commandOwnerProcessHandle(t, pid)
	waited = true
	if err := command.Wait(); err != nil {
		t.Fatalf("CLI did not exit normally: %v", err)
	}
	commandOwnerAssertTerminated(t, "descendant after successful Wait", leaf)
}

func TestCommandOwnerTerminationKillsWindowsTree(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner := commandOwnerFixtureCommand(t, ctx, "owner", dir)
	// This outer job is only a cleanup fence and remains OPEN throughout the
	// assertions. Killing owner directly must close its own INNER job. The
	// outer command is neither canceled nor waited until assertions finish.
	fence, err := Start(owner, Options{ProcessGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = fence.Wait()
	})
	cliPID := waitChildPID(filepath.Join(dir, "cli.pid"), 10*time.Second)
	leafPID := waitChildPID(filepath.Join(dir, "leaf.pid"), 10*time.Second)
	if cliPID == 0 || leafPID == 0 {
		t.Fatal("owner did not start an observable CLI and descendant")
	}
	ownerHandle := commandOwnerProcessHandle(t, owner.Process.Pid)
	cli := commandOwnerProcessHandle(t, cliPID)
	leaf := commandOwnerProcessHandle(t, leafPID)
	if err := owner.Process.Kill(); err != nil {
		t.Fatalf("terminate owner without Go cleanup: %v", err)
	}
	commandOwnerAssertTerminated(t, "owner", ownerHandle)
	commandOwnerAssertTerminated(t, "CLI after owner termination", cli)
	commandOwnerAssertTerminated(t, "descendant after owner termination", leaf)
}

func TestCommandOwnerFixture(t *testing.T) {
	role := os.Getenv("IAPRO_COMMAND_OWNER_ROLE")
	if role == "" {
		return
	}
	dir := os.Getenv("IAPRO_COMMAND_OWNER_DIR")
	writePID := func(name string, pid int) {
		file := filepath.Join(dir, name+".pid")
		if err := os.WriteFile(file+".tmp", []byte(strconv.Itoa(pid)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".tmp", file); err != nil {
			t.Fatal(err)
		}
	}
	switch role {
	case "owner":
		cmd := commandOwnerFixtureCommand(t, context.Background(), "cli", dir)
		if _, err := Start(cmd, Options{ProcessGroup: true}); err != nil {
			t.Fatal(err)
		}
		writePID("cli", cmd.Process.Pid)
	case "cli", "cli-exit":
		cmd := commandOwnerFixtureCommand(t, context.Background(), "leaf", dir)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if role == "cli-exit" {
			return
		}
	case "leaf":
		writePID("leaf", os.Getpid())
	default:
		t.Fatalf("unknown command ownership fixture role%q", role)
	}
	// A timer keeps the helper alive independently of stdio/parent pipes;
	// only process/job termination ends these known fixture processes.
	for {
		time.Sleep(time.Hour)
	}
}
