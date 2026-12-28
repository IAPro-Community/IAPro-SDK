package codex

import (
	"context"
	"os/exec"
	"runtime"
	"testing"

	"github.com/IAPro-Community/IAPro-SDK/providers/process"
)

func TestCheckLoginStatusRecognizesAPIKeyConfigured(t *testing.T) {
	launch := func(ctx context.Context) (*exec.Cmd, error) {
		if runtime.GOOS == "windows" {
			return exec.CommandContext(ctx, "cmd.exe", "/c", "echo API key configured"), nil
		}
		return exec.CommandContext(ctx, "sh", "-c", "printf 'API key configured\\n'"), nil
	}
	ok, err := CheckLoginStatusWithOptions(context.Background(), launch, process.Options{ProcessGroup: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatal("expected API key configured to be recognized as authenticated")
	}
}
