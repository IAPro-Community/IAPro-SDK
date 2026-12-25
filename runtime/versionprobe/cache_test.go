package versionprobe

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoalescingAndInvalidation(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(bin, []byte("v1"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	c := New(func(context.Context, string, []string, []string, string) (string, error) {
		calls.Add(1)
		return "cli 1.0", nil
	}, time.Now)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := c.Detect(context.Background(), bin, nil, []string{"HOME=a"}, ""); got.Version != "cli 1.0" {
				t.Errorf("version: %+v", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	c.Detect(context.Background(), bin, nil, []string{"HOME=b"}, "")
	if err := os.WriteFile(bin, []byte("upgraded"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Detect(context.Background(), bin, nil, []string{"HOME=b"}, "")
	c.Invalidate()
	c.Detect(context.Background(), bin, nil, []string{"HOME=b"}, "")
	if calls.Load() != 4 {
		t.Fatalf("calls=%d; environment, binary and invalidation must refresh", calls.Load())
	}
}

func TestCacheNilAndZeroValueFailClosed(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if r := New(nil, nil).Detect(ctx, binary, nil, nil, ""); r.Error == "" {
		t.Fatalf("nil runner must fail closed, got %+v", r)
	}
	var zero Cache
	if r := zero.Detect(ctx, binary, nil, nil, ""); r.Error == "" {
		t.Fatalf("zero-value cache must fail closed, got %+v", r)
	}
	zero.Invalidate() // must not panic
	var nilCache *Cache
	if r := nilCache.Detect(ctx, binary, nil, nil, ""); r.Error == "" {
		t.Fatalf("nil cache must fail closed, got %+v", r)
	}
	nilCache.Invalidate() // must not panic
	// Nil clock defaults to time.Now and a real runner still works.
	c := New(func(context.Context, string, []string, []string, string) (string, error) {
		return "1.2.3", nil
	}, nil)
	if r := c.Detect(ctx, binary, nil, nil, ""); r.Version != "1.2.3" || r.Error != "" {
		t.Fatalf("nil clock with runner: %+v", r)
	}
}
