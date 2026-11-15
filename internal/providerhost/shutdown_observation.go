package providerhost

import (
	"context"
	"errors"
)

// CloseObservation separates a returned cleanup error from actual retirement.
// Error is retained; it never grants permission to release dependent stores.
type CloseObservation struct {
	Started, Retired bool
	Error            error
}

func (r *Resources) ObserveClose() (CloseObservation, <-chan struct{}) {
	if r == nil {
		return CloseObservation{Retired: true}, nil
	}
	r.closeMu.Lock()
	defer r.closeMu.Unlock()
	if r.closeChanged == nil {
		r.closeChanged = make(chan struct{})
	}
	return CloseObservation{Started: r.closeDone != nil, Retired: r.closeRetired, Error: r.closeErr}, r.closeChanged
}

// WaitRetired observes a Close already requested by the caller. A terminal
// cleanup uncertainty can keep this wait pending indefinitely. It neither
// force-closes nor retries a native operation whose outcome is unknown.
func (r *Resources) WaitRetired(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		state, changed := r.ObserveClose()
		if state.Retired {
			return state.Error
		}
		select {
		case <-changed:
		case <-ctx.Done():
			state, _ = r.ObserveClose()
			if state.Retired {
				return state.Error
			}
			return ctx.Err()
		}
	}
}

func (r *Resources) publishClose(err error, retired bool) {
	r.closeMu.Lock()
	r.closeErr, r.closeRetired = err, retired
	if retired {
		close(r.closeDone)
	}
	r.signalCloseLocked()
	r.closeMu.Unlock()
}

func (r *Resources) signalCloseLocked() {
	if r.closeChanged != nil {
		close(r.closeChanged)
	}
	r.closeChanged = make(chan struct{})
}

func (r *Resources) joinNativeClose(prior error) error {
	// Start the native owner's retained procedure; observations surface a
	// sibling failure without abandoning other still-draining installations.
	done := make(chan error, 1)
	go func() { done <- r.native.close(context.Background()) }()
	for {
		state, changed := r.native.observeClose()
		if state.Err != nil {
			r.publishClose(errors.Join(prior, state.Err), false)
		}
		if state.Settled {
			return <-done
		}
		select {
		case <-changed:
		case err := <-done:
			return err
		}
	}
}

func (r *Resources) closeFailedOpen(cause error) error {
	closeErr := r.Close(context.Background())
	state, _ := r.ObserveClose()
	if !state.Retired {
		r.log.Error("provider partial-open owner retained", "module", "providerhost",
			"effect", "dependencies_retained_until_actual_retirement", "cause", closeErr)
		closeErr = errors.Join(closeErr, r.WaitRetired(context.Background()))
	}
	return errors.Join(cause, closeErr)
}
