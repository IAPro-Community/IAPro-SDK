//go:build windows

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCommandRequestedJobFailuresNeverDispatchCLI(t *testing.T) {
	for _, attempt := range []struct {
		name     string
		allocate func() (syscall.Handle, error)
		started  bool
	}{
		{"allocation", func() (syscall.Handle, error) { return 0, syscall.ERROR_ACCESS_DENIED }, false},
		// The current-process pseudo handle is not a job object and cannot be
		// reassigned/reused as a newly allocated real handle during Start.
		{"assignment", func() (syscall.Handle, error) { return syscall.Handle(^uintptr(0)), nil }, true},
	} {
		t.Run(attempt.name, func(t *testing.T) {
			original := createProcessJob
			createProcessJob = attempt.allocate
			t.Cleanup(func() { createProcessJob = original })
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(t.TempDir(), "dispatch.marker")
			cmd := exec.CommandContext(context.Background(), executable, "-test.run=^TestCommandDispatchFixture$")
			cmd.Env = []string{"IAPRO_COMMAND_DISPATCH_MARKER=" + marker, "SystemRoot=" + os.Getenv("SystemRoot")}
			command, err := Start(cmd, Options{ProcessGroup: true})
			if err == nil {
				_ = command.Wait()
				t.Fatal("requested job failure admitted the command")
			}
			if !errors.Is(err, ErrNotDispatched) {
				t.Fatalf("pre-execution job failure = %v", err)
			}
			if attempt.started {
				if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
					t.Fatal("failed assignment left a suspended process unreaped")
				}
			} else if cmd.Process != nil {
				t.Fatal("failed allocation started a process")
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("CLI executed before job failure: %v", err)
			}
		})
	}
}
