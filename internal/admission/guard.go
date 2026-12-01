// Package admission guards synchronous, single-use callbacks supplied to host ports.
package admission

import "sync"

// Run rejects missing, repeated and late invocations and preserves effect
// errors if the host returns nil. The host must call synchronously while
// holding its authorization and exclusion boundary; this is not a lease.
func Run[T any](denied error, admit func(func(T) error) error, effect func(T) error) error {
	var mu sync.Mutex
	var entered, closed bool
	var result error

	err := admit(func(value T) error {
		mu.Lock()
		defer mu.Unlock()
		if entered || closed {
			return denied
		}
		entered = true
		result = effect(value)
		return result
	})
	mu.Lock()
	defer mu.Unlock()
	closed = true
	if err != nil {
		return err
	}
	if !entered {
		return denied
	}
	return result
}
