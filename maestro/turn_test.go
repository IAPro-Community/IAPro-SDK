package maestro

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func sample(t *testing.T) TurnRequest {
	t.Helper()
	return TurnRequest{SchemaVersion: 1, TurnID: "turn-1", SessionID: "chat-1", Provider: "codex", CWD: t.TempDir(), Prompt: "git status"}
}
func reply(r TurnRequest) PreparedTurn {
	sum := sha256.Sum256([]byte(r.Prompt))
	return PreparedTurn{SchemaVersion: 1, TurnID: r.TurnID, SessionID: r.SessionID, Provider: r.Provider, PromptDigest: hex.EncodeToString(sum[:]), RoutingVersion: 3, Complexity: "MICRO", ContextBudget: 1500, Skills: []string{}, ContinuationOwner: "native-provider"}
}
func TestPrepare(t *testing.T) {
	req := sample(t)
	out, err := Prepare(context.Background(), helperLaunch("valid"), req)
	if err != nil || out.ContextBudget != 1500 || out.DispatchAllowed {
		t.Fatalf("prepare failed: %#v %v", out, err)
	}
}
func TestPrepareFailsClosed(t *testing.T) {
	for _, mode := range []string{"mismatch", "authority", "missing", "extra", "invalid", "overflow", "failure"} {
		t.Run(mode, func(t *testing.T) {
			_, err := Prepare(context.Background(), helperLaunch(mode), sample(t))
			if err == nil || strings.Contains(err.Error(), "private prompt") {
				t.Fatalf("expected safe failure, got %v", err)
			}
		})
	}
}
func TestInvalidRequestDoesNotLaunch(t *testing.T) {
	req := sample(t)
	req.Provider = "unknown"
	called := false
	_, err := Prepare(context.Background(), func(context.Context) (*exec.Cmd, error) { called = true; return nil, nil }, req)
	if !errors.Is(err, ErrInvalidRequest) || called {
		t.Fatalf("invalid request dispatched: %v %v", called, err)
	}
}
func TestCancelDoesNotLaunch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	_, err := Prepare(ctx, func(context.Context) (*exec.Cmd, error) { called = true; return nil, nil }, sample(t))
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("cancel: %v %v", called, err)
	}
}
func TestProviderAlias(t *testing.T) {
	if CanonicalProvider("agy") != "antigravity" || CanonicalProvider("unknown") != "" {
		t.Fatal("bad canonical provider")
	}
}
func helperLaunch(mode string) Launch {
	return func(ctx context.Context) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMaestroHelper$")
		cmd.Env = append(os.Environ(), "SDK_MAESTRO_HELPER="+mode)
		return cmd, nil
	}
}
func TestMaestroHelper(t *testing.T) {
	mode := os.Getenv("SDK_MAESTRO_HELPER")
	if mode == "" {
		return
	}
	var r TurnRequest
	if json.NewDecoder(os.Stdin).Decode(&r) != nil {
		os.Exit(2)
	}
	p := reply(r)
	switch mode {
	case "mismatch":
		p.TurnID = "wrong"
	case "authority":
		p.DispatchAllowed = true
	case "invalid":
		p.Skills = []string{"../private"}
	case "overflow":
		os.Stdout.WriteString(strings.Repeat("x", maxResponseBytes+1))
		os.Exit(0)
	case "failure":
		os.Stderr.WriteString("private prompt")
		os.Exit(1)
	case "missing", "extra":
		b, _ := json.Marshal(p)
		var fields map[string]any
		_ = json.Unmarshal(b, &fields)
		if mode == "missing" {
			delete(fields, "dispatchAllowed")
		} else {
			fields["unknown"] = true
		}
		_ = json.NewEncoder(os.Stdout).Encode(fields)
		os.Exit(0)
	}
	_ = json.NewEncoder(os.Stdout).Encode(p)
	os.Exit(0)
}
