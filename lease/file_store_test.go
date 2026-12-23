// SPDX-License-Identifier: MIT

package lease

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFileStorePersistsMonotonicFenceAndRequiresReconciliation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{OwnerID: "owner-private", Provider: "codex", AccountID: "account-private"}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	coordinator, err := New(store, clock)
	if err != nil {
		t.Fatal(err)
	}
	first, err := coordinator.Acquire(context.Background(), key, "product-a", time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Release(context.Background(), key, first, true); err != nil {
		t.Fatal(err)
	}

	reopened, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	secondCoordinator, err := New(reopened, clock)
	if err != nil {
		t.Fatal(err)
	}
	second, err := secondCoordinator.Acquire(context.Background(), key, "product-b", time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	if second.Fence != first.Fence+1 || second.Revision != first.Revision+2 {
		t.Fatalf("fence/revision did not survive store reopen: first=%+v second=%+v", first, second)
	}
	if _, err := coordinator.Renew(context.Background(), key, first, time.Minute); !errors.Is(err, ErrStale) {
		t.Fatalf("stale generation renewed after takeover: %v", err)
	}

	now = now.Add(2 * time.Minute)
	if _, err := secondCoordinator.Acquire(context.Background(), key, "product-c", time.Minute, 0); !errors.Is(err, ErrReconcile) {
		t.Fatalf("expiry alone allowed takeover: %v", err)
	}
	third, err := secondCoordinator.Acquire(context.Background(), key, "product-c", time.Minute, second.Fence)
	if err != nil {
		t.Fatal(err)
	}
	if third.Fence != second.Fence+1 {
		t.Fatalf("reconciled takeover did not advance fencing token: prior=%d next=%d", second.Fence, third.Fence)
	}

	contents, err := os.ReadFile(filepath.Join(dir, "leases.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, privateValue := range []string{key.OwnerID, key.Provider, key.AccountID} {
		if bytes.Contains(contents, []byte(privateValue)) {
			t.Fatalf("lease store persisted raw identity %q", privateValue)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Fatalf("store directory mode = %04o, want 0700", got)
		}
		info, err = os.Stat(filepath.Join(dir, "leases.json"))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("store file mode = %04o, want 0600", got)
		}
	}
}

func TestFileStoreCASSerializesSeparateProcesses(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	const helperEnv = "IAPRO_SDK_LEASE_FILE_HELPER"
	type helper struct {
		cmd    *exec.Cmd
		stdin  io.WriteCloser
		stdout *bufio.Reader
	}
	startHelper := func(holder string) *helper {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestFileStoreCrossProcessHelper$")
		cmd.Env = append(os.Environ(), helperEnv+"=1", "IAPRO_SDK_LEASE_DIR="+dir, "IAPRO_SDK_LEASE_HOLDER="+holder)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		result := &helper{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}
		ready, err := result.stdout.ReadString('\n')
		if err != nil || strings.TrimSpace(ready) != "ready" {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("lease helper did not become ready: line=%q err=%v stderr=%s", ready, err, stderr.String())
		}
		return result
	}
	first := startHelper("product-a")
	second := startHelper("product-b")
	if _, err := io.WriteString(first.stdin, "acquire\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(second.stdin, "acquire\n"); err != nil {
		t.Fatal(err)
	}
	type result struct {
		Acquired bool   `json:"acquired"`
		Fence    uint64 `json:"fence"`
		Error    string `json:"error,omitempty"`
	}
	readResult := func(h *helper) result {
		t.Helper()
		line, err := h.stdout.ReadString('\n')
		if err != nil {
			t.Fatalf("read lease helper result: line=%q err=%v", line, err)
		}
		var decoded result
		if err := json.Unmarshal([]byte(line), &decoded); err != nil {
			t.Fatalf("decode lease helper result %q: %v", line, err)
		}
		return decoded
	}
	firstResult := readResult(first)
	secondResult := readResult(second)
	if firstResult.Acquired == secondResult.Acquired {
		t.Fatalf("separate processes must have exactly one lease holder: first=%+v second=%+v", firstResult, secondResult)
	}
	winner := first
	if !firstResult.Acquired {
		winner = second
		if firstResult.Error != ErrBusy.Error() {
			t.Fatalf("losing process error = %q, want account busy", firstResult.Error)
		}
	} else if secondResult.Error != ErrBusy.Error() {
		t.Fatalf("losing process error = %q, want account busy", secondResult.Error)
	}
	_, _ = io.WriteString(winner.stdin, "release\n")
	_ = winner.stdin.Close()
	if err := winner.cmd.Wait(); err != nil {
		t.Fatalf("wait for winning process: %v", err)
	}
	loser := first
	if winner == first {
		loser = second
	}
	_ = loser.stdin.Close()
	if err := loser.cmd.Wait(); err != nil {
		t.Fatalf("wait for losing process: %v", err)
	}
}

func TestFileStoreCrossProcessHelper(t *testing.T) {
	if os.Getenv("IAPRO_SDK_LEASE_FILE_HELPER") != "1" {
		return
	}
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	reader := bufio.NewReader(os.Stdin)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	store, err := NewFileStore(os.Getenv("IAPRO_SDK_LEASE_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := New(store, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := coordinator.Acquire(context.Background(), Key{OwnerID: "owner", Provider: "codex", AccountID: "shared-account"}, os.Getenv("IAPRO_SDK_LEASE_HOLDER"), time.Minute, 0)
	result := struct {
		Acquired bool   `json:"acquired"`
		Fence    uint64 `json:"fence"`
		Error    string `json:"error,omitempty"`
	}{Acquired: err == nil, Fence: lease.Fence}
	if err != nil {
		result.Error = err.Error()
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		t.Fatal(err)
	}
	if err != nil {
		return
	}
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}

func TestFileStoreProcessLockWaitsAndHonorsCancellation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFileStoreLockCrossProcessHelper$")
	cmd.Env = append(os.Environ(), "IAPRO_SDK_LEASE_LOCK_HELPER=1", "IAPRO_SDK_LEASE_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stdout)
	ready, err := reader.ReadString('\n')
	if err != nil || strings.TrimSpace(ready) != "ready" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("lock helper did not become ready: line=%q err=%v", ready, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err = store.Load(ctx, Key{OwnerID: "owner", Provider: "codex", AccountID: "account"})
	if !errors.Is(err, context.DeadlineExceeded) {
		_, _ = io.WriteString(stdin, "release\n")
		_ = stdin.Close()
		_ = cmd.Wait()
		t.Fatalf("process lock was not held or cancellation was ignored: %v", err)
	}
	if _, err := io.WriteString(stdin, "release\n"); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background(), Key{OwnerID: "owner", Provider: "codex", AccountID: "account"}); err != nil {
		t.Fatalf("store remained locked after holder released: %v", err)
	}
}

func TestFileStoreLockCrossProcessHelper(t *testing.T) {
	if os.Getenv("IAPRO_SDK_LEASE_LOCK_HELPER") != "1" {
		return
	}
	dir := os.Getenv("IAPRO_SDK_LEASE_DIR")
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(store.dir, "leases.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unlock, err := lockFile(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

func TestFileStoreRejectsCorruptAndNonRegularFiles(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.dir, "leases.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"records":{} } trailing`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background(), Key{OwnerID: "o", Provider: "p", AccountID: "a"}); err == nil {
		t.Fatal("corrupt lease JSON was accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background(), Key{OwnerID: "o", Provider: "p", AccountID: "a"}); err == nil {
		t.Fatal("non-regular lease data path was accepted")
	}
	if runtime.GOOS != "windows" {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "private-target")
		if err := os.WriteFile(target, []byte(`{"version":1,"records":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load(context.Background(), Key{OwnerID: "o", Provider: "p", AccountID: "a"}); err == nil {
			t.Fatal("symlink lease data path was accepted")
		}
	}
}

func TestNewFileStoreRejectsBroadlyAccessibleDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows security is governed by the host-provided ACL")
	}
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Mkdir applies the caller's umask; force the unsafe fixture permissions
	// so the rejection is exercised even by private-build runners.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileStore(dir); err == nil {
		t.Fatal("world/group accessible store directory was accepted")
	}
}

func TestNewFileStoreDoesNotResetFenceWhenSaltIsLost(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := New(store, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Acquire(context.Background(), Key{OwnerID: "owner", Provider: "codex", AccountID: "account"}, "product", time.Minute, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "leases.salt")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileStore(dir); err == nil {
		t.Fatal("missing salt silently created a new fencing namespace")
	}
}
