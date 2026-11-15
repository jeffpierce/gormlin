package providerruntime

import "context"

// WaitRetirement joins the registry's one retirement loop after Close. A
// returned failed-owner result is not retirement and does not discard that
// owner's identity, credential or error. Caller cancellation ends only waiting.
func (r *Registry) WaitRetirement(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-r.retireDone:
	default:
		select {
		case <-r.retireDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed || len(r.resources) != 0 || len(r.candidates) != 0 || r.pending != nil {
		return runtimeError("ERR-RUNTIME-RETIREMENT-HELD", "Provider resource retirement remains unconfirmed.")
	}
	return nil
}
