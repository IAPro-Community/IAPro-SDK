package gitops

import (
	"errors"
	"testing"
)

func TestRunAdmittedEffect(t *testing.T) {
	var calls int
	failure := errors.New("mutation outcome")
	effect := func() error {
		calls++
		return failure
	}
	var saved func() error
	err := runAdmittedEffect(func(callback func() error) error {
		saved = callback
		return nil
	}, effect)
	if !errors.Is(err, ErrInvalidPlan) || !errors.Is(saved(), ErrInvalidPlan) || calls != 0 {
		t.Fatalf("missing or late invocation: err=%v calls=%d", err, calls)
	}
	err = runAdmittedEffect(func(callback func() error) error {
		if !errors.Is(callback(), failure) {
			t.Fatal("first invocation lost effect result")
		}
		if !errors.Is(callback(), ErrInvalidPlan) {
			t.Fatal("duplicate invocation accepted")
		}
		return nil
	}, effect)
	if !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("effect result=%v calls=%d", err, calls)
	}
	denied := errors.New("denied")
	err = runAdmittedEffect(func(func() error) error { return denied }, effect)
	if !errors.Is(err, denied) || calls != 1 {
		t.Fatalf("denied effect: err=%v calls=%d", err, calls)
	}
}
