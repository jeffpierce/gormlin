package main

import "github.com/jeffpierce/gormlin/internal/joblifecycle"

// Transfer owns the exact retry, but only Done proves the registration has
// detached and its original Jobs wrapper may be released.
func drainDAGKindRegistration(registration *joblifecycle.KindRegistration) error {
	if registration == nil {
		return nil
	}
	err := registration.TryClose()
	if err == nil {
		return nil
	}
	registration.Transfer()
	select {
	case <-registration.Done():
		return nil
	default:
		return err
	}
}

// A pending registration still owns callbacks into the window graph. A panic
// from the diagnostic must not let that graph or process retire ahead of it:
// the wait below runs in a defer. The wait is bounded by the shutdown budget
// (nil budget: unbounded). It reports whether the registration drained.
func awaitDAGKindRegistration(registration *joblifecycle.KindRegistration, pending func(error), budget *shutdownBudget) (drained bool) {
	err := drainDAGKindRegistration(registration)
	if err == nil {
		return true
	}
	defer func() { drained = budget.wait("dag-kind-registration", registration.Done(), nil) }()
	pending(err)
	return false
}

// awaitDAGDeletionGuards waits for the entered uses of one DAG drain book, up to
// the shutdown budget, polling tick (may be nil). It reports whether the drain
// finished; pending logs that it had not yet.
func awaitDAGDeletionGuards(name string, done <-chan struct{}, pending func(), budget *shutdownBudget, tick func()) (drained bool) {
	select {
	case <-done:
		return true
	default:
	}
	// Even a diagnostic panic cannot release dependencies before the exact
	// entered guards have returned and their Jobs uses have drained, or the
	// budget is spent.
	defer func() { drained = budget.wait(name, done, tick) }()
	pending()
	return false
}
