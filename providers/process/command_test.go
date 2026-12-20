package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCommandStartFailureIsNotDispatched(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), filepath.Join(t.TempDir(), "missing-cli"))
	if _, err := Start(cmd, Options{ProcessGroup: true}); !errors.Is(err, ErrNotDispatched) || !errors.Is(err, ErrLaunch) {
		t.Fatalf("unstarted command = %v", err)
	}
	if cmd.Process != nil {
		t.Fatal("failed launch published a process")
	}
}

func TestCommandWaitFailureCannotCertifyNoDispatch(t *testing.T) {
	cmd, err := shellCommand(context.Background(), "exit 7")
	if err != nil {
		t.Fatal(err)
	}
	command, err := Start(cmd, Options{ProcessGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	err = command.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 || errors.Is(err, ErrNotDispatched) {
		t.Fatalf("dispatched exit = %v", err)
	}
}

func TestCommandRejectsAlreadyStartedWithoutNoDispatchCertificate(t *testing.T) {
	cmd, err := shellCommand(context.Background(), "exit 0")
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	if _, err := Start(cmd, Options{}); !errors.Is(err, ErrLaunch) || errors.Is(err, ErrNotDispatched) {
		t.Fatalf("externally started command = %v", err)
	}
}

// Windows failure tests use an actual process created suspended. A marker
// would prove it was wrongly resumed before a failed job assignment.
func TestCommandDispatchFixture(t *testing.T) {
	if path := os.Getenv("IAPRO_COMMAND_DISPATCH_MARKER"); path != "" {
		if os.WriteFile(path, []byte("dispatched"), 0o600) != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
}
