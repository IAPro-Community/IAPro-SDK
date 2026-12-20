package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/providers/process"
)

const nonTurnFixtureMode = "IAPRO_NON_TURN_PROCESS_FIXTURE"
const nonTurnFixtureDir = "IAPRO_NON_TURN_PROCESS_DIR"

type nonTurnReady struct {
	PID int    `json:"pid"`
	URL string `json:"url"`
}

// The child serves its PID on loopback so its lifetime can be observed on every
// supported OS without trusting PID existence or treating a zombie as running.
func TestNonTurnProcessFixture(t *testing.T) {
	dir := os.Getenv(nonTurnFixtureDir)
	switch os.Getenv(nonTurnFixtureMode) {
	case "child":
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(2)
		}
		ready := nonTurnReady{PID: os.Getpid(), URL: "http://" + listener.Addr().String()}
		raw, err := json.Marshal(ready)
		if err != nil || os.WriteFile(filepath.Join(dir, "ready.json"), raw, 0o600) != nil {
			os.Exit(2)
		}
		_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strconv.Itoa(os.Getpid()))
		}))
		os.Exit(0)
	case "parent":
		executable, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		child := exec.Command(executable, "-test.run=^TestNonTurnProcessFixture$")
		child.Env = nonTurnEnvironment("child", dir)
		if child.Start() != nil {
			os.Exit(2)
		}
		go func() {
			reader := bufio.NewReader(os.Stdin)
			if _, err := reader.ReadString('\n'); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "request.seen"), []byte("received"), 0o600)
			}
		}()
		_ = child.Wait()
		os.Exit(0)
	}
}

func nonTurnEnvironment(mode, dir string) []string {
	result := []string{nonTurnFixtureMode + "=" + mode, nonTurnFixtureDir + "=" + dir}
	// Windows process creation/runtime may need these non-secret OS paths. No
	// provider credentials, personal HOME, PATH or session configuration passes.
	for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP"} {
		if value := os.Getenv(key); value != "" {
			result = append(result, key+"="+value)
		}
	}
	return result
}

var nonTurnHTTP = &http.Client{
	Timeout:   200 * time.Millisecond,
	Transport: &http.Transport{DisableKeepAlives: true},
}

func nonTurnAlive(ready nonTurnReady) bool {
	response, err := nonTurnHTTP.Get(ready.URL)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 64))
	return err == nil && response.StatusCode == http.StatusOK && string(raw) == strconv.Itoa(ready.PID)
}

func nonTurnLaunch(t *testing.T) (Launch, string) {
	t.Helper()
	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var ready nonTurnReady
		raw, err := os.ReadFile(filepath.Join(dir, "ready.json"))
		if err == nil && json.Unmarshal(raw, &ready) == nil && ready.PID > 0 && nonTurnAlive(ready) {
			if child, err := os.FindProcess(ready.PID); err == nil {
				_ = child.Kill()
				_ = child.Release()
			}
		}
	})
	return func(ctx context.Context) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, executable, "-test.run=^TestNonTurnProcessFixture$")
		cmd.Env = nonTurnEnvironment("parent", dir)
		cmd.Dir = dir
		return cmd, nil
	}, dir
}

func waitNonTurnReady(t *testing.T, dir string) nonTurnReady {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(filepath.Join(dir, "ready.json"))
		var ready nonTurnReady
		if err == nil && json.Unmarshal(raw, &ready) == nil && ready.PID > 0 &&
			strings.HasPrefix(ready.URL, "http://127.0.0.1:") && nonTurnAlive(ready) {
			return ready
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("owned descendant did not signal readiness")
	return nonTurnReady{}
}

func nonTurnConnectionRefused(err error) bool {
	if runtime.GOOS == "windows" {
		// syscall.ECONNREFUSED is an invented application errno on Windows,
		// not Winsock's WSAECONNREFUSED (10061). net returns the native value.
		const winsockConnectionRefused = syscall.Errno(10061)
		return errors.Is(err, winsockConnectionRefused)
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

func requireNonTurnGone(t *testing.T, ready nonTurnReady) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var lastDialError error
	for time.Now().Before(deadline) {
		connection, err := net.DialTimeout("tcp", strings.TrimPrefix(ready.URL, "http://"), 200*time.Millisecond)
		lastDialError = err
		if nonTurnConnectionRefused(err) {
			return
		}
		if connection != nil {
			_ = connection.Close()
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("descendant %d listener did not reach connection-refused state after cancellation/Close; last dial: %v", ready.PID, lastDialError)
}

func TestNonTurnLoginCancellationReapsDescendant(t *testing.T) {
	launch, dir := nonTurnLaunch(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		ok, err := CheckLoginStatusWithOptions(ctx, launch, process.Options{ProcessGroup: true})
		if ok {
			err = errors.New("synthetic process reported authenticated")
		}
		result <- err
	}()
	ready := waitNonTurnReady(t, dir)
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled status = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled status did not return and reap its process")
	}
	requireNonTurnGone(t, ready)
}

func TestNonTurnRPCCloseReapsDescendant(t *testing.T) {
	launch, dir := nonTurnLaunch(t)
	rpc, err := StartStdioRPCWithOptions(context.Background(), launch, process.Options{ProcessGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rpc.Close() })
	ready := waitNonTurnReady(t, dir)
	closed := make(chan error, 2)
	for range 2 {
		go func() { closed <- rpc.Close() }()
	}
	for range 2 {
		select {
		case err := <-closed:
			if err != nil {
				t.Fatalf("Close = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent Close did not reap the process")
		}
	}
	requireNonTurnGone(t, ready)
}

func TestNonTurnPendingRPCCancellationClosesTransport(t *testing.T) {
	launch, dir := nonTurnLaunch(t)
	rpc, err := StartStdioRPCWithOptions(context.Background(), launch, process.Options{ProcessGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rpc.Close() })
	ready := waitNonTurnReady(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := rpc.Call(ctx, "fixture/pending", nil)
		result <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "request.seen")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture never received the pending request")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("pending cancellation = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending RPC cancellation deadlocked")
	}
	requireNonTurnGone(t, ready)
	if _, err := rpc.Call(context.Background(), "fixture/after-cancel", nil); !errors.Is(err, ErrProtocol) {
		t.Fatalf("closed transport accepted another request: %v", err)
	}
}
