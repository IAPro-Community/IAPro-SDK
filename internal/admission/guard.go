// Package admission guards synchronous, single-use callbacks supplied to host ports.
package admission

import (
	"errors"
	"sync"
)

// Run rejects missing, repeated and late invocations and preserves both host
// and effect errors. The host must call synchronously while holding its
// authorization and exclusion boundary; this guard cannot establish a lease.
// If an effect is still running when admission returns, wait for its result
// and report a contract violation rather than reporting success.
func Run[T any](denied error, admit func(func(T) error) error, effect func(T) error) error {
	var mu sync.Mutex
	var entered, closed, completed bool
	var result error
	done := make(chan struct{})

	hostErr := admit(func(value T) (effectErr error) {
		mu.Lock()
		if entered || closed {
			mu.Unlock()
			return denied
		}
		entered = true
		mu.Unlock()

		// A reentrant or concurrent duplicate must be rejected without waiting
		// for the first effect, which may itself be waiting on that caller.
		returned := false
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			if !returned {
				effectErr = denied
			}
			result = effectErr
			completed = true
			close(done)
		}()
		effectErr = effect(value)
		returned = true
		return effectErr
	})
	mu.Lock()
	closed = true
	started, finished := entered, completed
	mu.Unlock()

	if !started {
		if hostErr != nil {
			return hostErr
		}
		return denied
	}
	<-done
	if !finished {
		hostErr = combine(hostErr, denied)
	}
	return combine(hostErr, result)
}

func combine(hostErr, effectErr error) error {
	if hostErr == nil {
		return effectErr
	}
	if effectErr == nil {
		return hostErr
	}
	return errors.Join(hostErr, effectErr)
}
