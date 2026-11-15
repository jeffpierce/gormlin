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
// from the diagnostic must not let that graph or process retire ahead of it.
func awaitDAGKindRegistration(registration *joblifecycle.KindRegistration, pending func(error)) {
	if err := drainDAGKindRegistration(registration); err != nil {
		defer func() { <-registration.Done() }()
		pending(err)
	}
}

func awaitDAGDeletionGuards(done <-chan struct{}, pending func()) {
	select {
	case <-done:
		return
	default:
	}
	// Even a diagnostic panic cannot release dependencies before the exact
	// entered guards have returned and their Jobs uses have drained.
	defer func() { <-done }()
	pending()
}
