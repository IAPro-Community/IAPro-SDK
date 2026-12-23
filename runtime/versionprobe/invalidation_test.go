package versionprobe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func probeFixture(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(binary, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	return binary
}

func TestInvalidationPreservesActiveProbeLimit(t *testing.T) {
	for _, cancelWaiters := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel_waiters=%t", cancelWaiters), func(t *testing.T) {
			binary := probeFixture(t)
			started := make(chan struct{}, maxEntries)
			release := make(chan struct{})
			var releaseOnce sync.Once
			var callers sync.WaitGroup
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			defer func() {
				releaseOnce.Do(func() { close(release) })
				callers.Wait()
			}()
			var overflowCalls atomic.Int32
			cache := New(func(ctx context.Context, _ string, args, _ []string, _ string) (string, error) {
				if args[0] != "held" {
					overflowCalls.Add(1)
					return "cli current", nil
				}
				started <- struct{}{}
				select {
				case <-release:
					return "cli previous", nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}, time.Now)
			callers.Add(maxEntries)
			for i := range maxEntries {
				go func(i int) {
					defer callers.Done()
					cache.Detect(ctx, binary, []string{"held", fmt.Sprint(i)}, nil, "")
				}(i)
			}
			watchdog := time.NewTimer(4 * time.Second)
			defer watchdog.Stop()
			for range maxEntries {
				select {
				case <-started:
				case <-watchdog.C:
					t.Fatal("probes did not start before the watchdog")
				}
			}
			// Keep the old flights so cancelled waiters cannot make the test
			// mistake their return for completion of the shared runners.
			cache.mu.Lock()
			flights := make([]*flight, 0, len(cache.flights))
			for _, f := range cache.flights {
				flights = append(flights, f)
			}
			cache.mu.Unlock()
			if cancelWaiters {
				cancel()
				callers.Wait()
			}
			cache.Invalidate()
			got := cache.Detect(context.Background(), binary, []string{"overflow"}, nil, "")
			if got.Error != "version probe capacity reached" || got.Version != "unknown" || !got.Installed {
				t.Errorf("invalidation admitted work beyond the active limit: %+v", got)
			}
			if got := overflowCalls.Load(); got != 0 {
				t.Errorf("started %d additional runners while the old generation was active", got)
			}
			releaseOnce.Do(func() { close(release) })
			callers.Wait()
			for _, f := range flights {
				<-f.done
			}
			if got := cache.Detect(context.Background(), binary, []string{"after-release"}, nil, ""); got.Error != "" || got.Version != "cli current" {
				t.Errorf("completed old generation did not release capacity: %+v", got)
			}
		})
	}
}

func TestInvalidatedProbeCannotReplaceNewGeneration(t *testing.T) {
	binary := probeFixture(t)
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	oldResult := make(chan Result, 1)
	var calls atomic.Int32
	cache := New(func(ctx context.Context, _ string, _, _ []string, _ string) (string, error) {
		if calls.Add(1) == 1 {
			close(oldStarted)
			select {
			case <-releaseOld:
				return "cli old", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "cli new", nil
	}, time.Now)
	go func() { oldResult <- cache.Detect(context.Background(), binary, nil, nil, "") }()
	<-oldStarted
	cache.Invalidate()
	newResult := cache.Detect(context.Background(), binary, nil, nil, "")
	close(releaseOld)
	old := <-oldResult
	if old.Error != "" || old.Version != "cli old" {
		t.Fatalf("original waiter lost its completed result: %+v", old)
	}
	if newResult.Error != "" || newResult.Version != "cli new" {
		t.Fatalf("new generation reused stale result: %+v", newResult)
	}
	if got := cache.Detect(context.Background(), binary, nil, nil, ""); got.Error != "" || got.Version != "cli new" {
		t.Fatalf("old generation replaced the new cache entry: %+v", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("generation cache executed %d probes, want exactly old and new", got)
	}
}
