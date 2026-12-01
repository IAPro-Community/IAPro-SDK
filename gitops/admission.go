package gitops

import "sync"

// runAdmittedEffect keeps mutation callbacks single-use and rejects missing
// or late invocation. The host must invoke the callback synchronously while
// holding authorization and exclusion; this guard does not establish a lease.
func runAdmittedEffect(admit func(func() error) error, effect func() error) error {
	var mu sync.Mutex
	var entered, closed bool
	var result error

	err := admit(func() error {
		mu.Lock()
		defer mu.Unlock()
		if entered || closed {
			return ErrInvalidPlan
		}
		entered = true
		result = effect()
		return result
	})
	mu.Lock()
	defer mu.Unlock()
	closed = true
	if err != nil {
		return err
	}
	if !entered {
		return ErrInvalidPlan
	}
	return result
}
