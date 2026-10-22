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
		r.closeMu.Unlock()
		go r.closeOwners()
	})
	r.closeMu.Lock()
	done := r.closeDone
	r.closeMu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
	}
	r.closeMu.Lock()
	defer r.closeMu.Unlock()
	return r.closeErr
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
	ctx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer cancel()
	if r.Runtime != nil {
		result = errors.Join(result, r.shutdownStep("runtime-retire", func() error {
			r.Runtime.Close()
			return waitRuntimeRetirement(ctx, r.Runtime)
		}))
	}
	if r.native != nil {
		result = errors.Join(result, r.shutdownStep("native-close", func() error { return r.native.close(ctx) }))
	}
	if r.Credentials != nil {
		result = errors.Join(result, r.shutdownStep("credentials-close", r.Credentials.Close))
	}
	r.closeMu.Lock()
	r.closeErr = result
	close(r.closeDone)
	r.closeMu.Unlock()
}

func waitRuntimeRetirement(ctx context.Context, runtime *providerruntime.Registry) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, runtimeRetireTimeout+5*time.Second)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		diagnostics := runtime.Diagnostics()
		if diagnostics.CandidateCount != 0 || diagnostics.Held {
			return resourceError("runtime_retirement_held")
		}
		failed := false
		for _, resource := range diagnostics.Resources {
			if resource.Status == "retirement_failed" || resource.Active || resource.LeaseCount != 0 {
				failed = true
				break
			}
		}
		if diagnostics.ResourceCount == 0 && !failed {
			return nil
		}
		if failed {
			return resourceError("runtime_retirement_unresolved")
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return resourceError("runtime_retirement_timeout")
			}
			return resourceError("runtime_retirement_cancelled")
		case <-tick.C:
		}
	}
}
