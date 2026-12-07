package admission

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunPreservesBothFailures(t *testing.T) {
	denied := errors.New("denied")
	hostErr := errors.New("host ledger failure")
	effectErr := errors.New("uncertain effect")
	got := Run(denied, func(fn func(int) error) error {
		_ = fn(1)
		return hostErr
	}, func(int) error { return effectErr })
	if !errors.Is(got, hostErr) || !errors.Is(got, effectErr) {
		t.Fatalf("lost failure: %v", got)
	}
	got = Run(denied, func(fn func(int) error) error {
		_ = fn(1)
		return hostErr
	}, func(int) error { return nil })
	if got != hostErr {
		t.Fatalf("host failure lost: %v", got)
	}
}

func TestRunRejectsConcurrentAndReentrantDuplicates(t *testing.T) {
	denied := errors.New("denied")
	var calls atomic.Int32
	var callback func(int) error
	got := Run(denied, func(fn func(int) error) error {
		callback = fn
		return fn(1)
	}, func(int) error {
		if calls.Add(1) != 1 {
			return errors.New("duplicate effect")
		}
		if err := callback(2); !errors.Is(err, denied) {
			t.Errorf("reentrant duplicate: %v", err)
		}
		other := make(chan error, 1)
		go func() { other <- callback(3) }()
		select {
		case err := <-other:
			if !errors.Is(err, denied) {
				t.Errorf("concurrent duplicate: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("duplicate blocked on effect")
		}
		return nil
	})
	if got != nil || calls.Load() != 1 {
		t.Fatalf("result=%v calls=%d", got, calls.Load())
	}
	if err := callback(4); !errors.Is(err, denied) {
		t.Fatalf("late callback: %v", err)
	}
}
