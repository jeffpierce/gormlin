package provideractivation

import "context"

// WaitPreparedRetirement joins the existing rejected-preparation owner. The
// host must first fence preparation and retire the runtime: resourceCount also
// includes owners transferred to that runtime. A failed owner is retained, not
// retried by this observation or counted as retired merely because Close returned.
func (a *Authority) WaitPreparedRetirement(ctx context.Context) error {
	if a == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		a.cleanupMu.Lock()
		if a.cleanupChanged == nil {
			a.cleanupChanged = make(chan struct{})
		}
		changed := a.cleanupChanged
		pending := a.cleanupRunning || len(a.cleanupQueue) != 0
		err := a.cleanupErr
		count := a.resourceCount.Load()
		a.cleanupMu.Unlock()
		if !pending {
			if err != nil {
				return err
			}
			if count != 0 {
				return failure("prepared_resource_retirement_unconfirmed")
			}
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (a *Authority) signalCleanupLocked() {
	if a.cleanupChanged != nil {
		close(a.cleanupChanged)
	}
	a.cleanupChanged = make(chan struct{})
}
