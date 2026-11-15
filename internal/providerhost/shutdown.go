package providerhost

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// ShutdownTimeout gives bounded native reconciliation and accounting a chance to
// finish. Deadline expiry still reports uncertainty; it never proves cleanup.
const ShutdownTimeout = 2 * time.Minute
const runtimeRetireTimeout = 100 * time.Second

func (r *Resources) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r.closeOnce.Do(func() {
		r.closeMu.Lock()
		r.closeDone = make(chan struct{})
		r.signalCloseLocked()
		r.closeMu.Unlock()
		go r.closeOwners()
	})
	for {
		state, changed := r.ObserveClose()
		if state.Retired || state.Error != nil {
			return state.Error
		}
		select {
		case <-ctx.Done():
			state, _ = r.ObserveClose()
			if state.Retired || state.Error != nil {
				return state.Error
			}
			return ctx.Err()
		case <-changed:
		}
	}
}

func (r *Resources) closeOwners() {
	if r.recovery != nil {
		_ = r.shutdownStep("recovery-cancel", func() error { r.recovery.cancel(); return nil })
	}
	// Wait for cancellation acknowledgement before closing shared owners.
	// A caller's Close deadline can expire, but cleanup remains owned here.
	_ = r.shutdownStep("operations-stop", func() error { r.operationOwner().stop(); return nil })
	var result error
	if r.recovery != nil {
		result = errors.Join(result, r.shutdownStep("recovery-close", func() error {
			return r.recovery.close(context.Background())
		}))
	}
	if r.Runtime != nil {
		result = errors.Join(result, r.shutdownStep("runtime-retire", func() error {
			r.Runtime.Close()
			return waitRuntimeRetirement(context.Background(), r.Runtime)
		}))
	}
	if r.Activation != nil {
		result = errors.Join(result, r.shutdownStep("prepared-retire", func() error {
			return r.Activation.WaitPreparedRetirement(context.Background())
		}))
	}
	if r.native != nil {
		result = errors.Join(result, r.shutdownStep("native-close", func() error { return r.joinNativeClose(result) }))
		state, _ := r.native.observeClose()
		if !state.Retired {
			result = errors.Join(result, resourceError("native_retirement_unconfirmed"))
		}
	}
	if result != nil {
		// All local procedures may have returned while native cleanup remains
		// unconfirmed. Keep credentials, accounting and outer roots reachable.
		r.publishClose(result, false)
		return
	}
	if r.Credentials != nil {
		result = errors.Join(result, r.shutdownStep("credentials-close", r.Credentials.Close))
	}
	if r.OAuthSessions != nil {
		result = errors.Join(result, r.shutdownStep("oauth-sessions-close", r.OAuthSessions.Close))
	}
	r.publishClose(result, result == nil)
}

func waitRuntimeRetirement(ctx context.Context, runtime *providerruntime.Registry) error {
	return runtime.WaitRetirement(ctx)
}
