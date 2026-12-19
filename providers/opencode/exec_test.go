package opencode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"

	"github.com/IAPro-Community/IAPro-SDK/providers"
	"github.com/IAPro-Community/IAPro-SDK/providers/process"
)

func TestFreshExecFixture(t *testing.T) {
	if os.Getenv("IAPRO_OPENCODE_FIXTURE") == "1" {
		input, err := io.ReadAll(os.Stdin)
		if err != nil || string(input) != "fixture prompt" {
			os.Exit(2)
		}
		fmt.Println(`{"type":"text","sessionID":"fixture","part":{"id":"p1","sessionID":"fixture","type":"text","text":"hello"}}`)
		fmt.Println(`{"type":"step_finish","sessionID":"fixture","part":{"id":"p2","sessionID":"fixture","type":"step-finish","reason":"stop"}}`)
		os.Exit(0)
	}
	ctx := context.Background()
	launches := 0
	launch := func(ctx context.Context) (*exec.Cmd, error) {
		launches++
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFreshExecFixture$")
		cmd.Env = append(os.Environ(), "IAPRO_OPENCODE_FIXTURE=1")
		return cmd, nil
	}
	if _, err := RunFreshExec(ctx, launch, "fixture prompt", nil, nil); !errors.Is(err, process.ErrNotDispatched) || launches != 0 {
		t.Fatalf("unverified launch: %v launches=%d", err, launches)
	}
	var got string
	result, err := RunFreshExec(ctx, launch, "fixture prompt", func(_ context.Context, session string) error {
		if session != "fixture" {
			return errors.New("wrong session")
		}
		return nil
	}, func(e providers.Event) error {
		got += e.Text
		return nil
	})
	if err != nil || got != "hello" || result.SessionID != "fixture" || result.InputTokens != nil {
		t.Fatalf("result: %+v %v", result, err)
	}
	if _, err := RunFreshExec(ctx, launch, "fixture prompt", func(context.Context, string) error {
		return errors.New("private verifier details")
	}, nil); !errors.Is(err, ErrTerminalUnverified) {
		t.Fatalf("unverified terminal: %v", err)
	}
}
