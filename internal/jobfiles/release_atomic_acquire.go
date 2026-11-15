package jobfiles

import "context"

// TryAcquireOwner acquires and binds one exact owner lease in a single slot
// transaction. On transferred=true the worker must not perform the effect or
// use any bound resource; Jobs owns their eventual release.
func (r *FinalizationRelease) TryAcquireOwner(ctx context.Context, id string) (*OwnerOperationLease, bool, error) {
	if r == nil || ctx == nil || !r.mu.TryLock() {
		return nil, false, ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if r.closed.Load() || !r.handoff || r.ready.Load() || r.owner != nil {
		return nil, false, ErrFinalizationChanged
	}
	if r.transferred.Load() {
		r.ready.Store(true)
		r.signalDrain()
		return nil, true, nil
	}
	owner, err := r.store.TryBeginOwnerOperation(ctx, id)
	if err != nil {
		if r.transferred.Load() {
			r.ready.Store(true)
			r.signalDrain()
			return nil, true, nil
		}
		return nil, false, err
	}
	r.owner = owner
	if r.transferred.Load() {
		r.ready.Store(true)
		r.signalDrain()
		return nil, true, nil
	}
	return owner, false, nil
}

// TryAcquirePin binds the original pin before it can be lost to shutdown.
// The returned pin is usable only when transferred is false.
func (r *FinalizationRelease) TryAcquirePin(ctx context.Context, id string) (*FinalizationPin, bool, error) {
	if r == nil || ctx == nil || !r.mu.TryLock() {
		return nil, false, ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if r.closed.Load() || !r.handoff || r.ready.Load() || r.pin != nil {
		return nil, false, ErrFinalizationChanged
	}
	if r.transferred.Load() {
		r.ready.Store(true)
		r.signalDrain()
		return nil, true, nil
	}
	pin, err := r.store.TryBeginFinalization(ctx, id)
	if err != nil {
		if r.transferred.Load() {
			r.ready.Store(true)
			r.signalDrain()
			return nil, true, nil
		}
		return nil, false, err
	}
	r.pin = pin
	if r.transferred.Load() {
		r.ready.Store(true)
		r.signalDrain()
		return nil, true, nil
	}
	return pin, false, nil
}
