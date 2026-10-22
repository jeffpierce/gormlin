package providerruntime

import (
	"context"
	"fmt"
)

func (r *Registry) enqueueRetire(states []*resourceState) {
	added := false
	r.mu.Lock()
	for _, state := range states {
		if state == nil || !r.idleLocked(state) {
			continue
		}
		state.status = resourceRetiring
		r.retirePending = append(r.retirePending, state)
		added = true
	}
	r.mu.Unlock()
	if added {
		r.signalRetire()
	}
}

func (r *Registry) signalRetire() {
	select {
	case r.retireWake <- struct{}{}:
	default:
	}
}

func (r *Registry) retireLoop() {
	defer close(r.retireDone)
	for {
		state := r.nextRetire()
		if state != nil {
			r.retireOne(state)
			continue
		}
		if r.shouldStopRetire() {
			return
		}
		<-r.retireWake
	}
}

func (r *Registry) nextRetire() *resourceState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.retirePending) == 0 {
		return nil
	}
	state := r.retirePending[0]
	copy(r.retirePending, r.retirePending[1:])
	r.retirePending[len(r.retirePending)-1] = nil
	r.retirePending = r.retirePending[:len(r.retirePending)-1]
	return state
}

func (r *Registry) retireOne(state *resourceState) {
	ctx, cancel := context.WithTimeout(context.Background(), r.retireTimeout)
	err := closeResource(state.owner, ctx)
	cancel()
	r.mu.Lock()
	if err != nil {
		state.status = resourceFailed
		state.retireError = fmt.Sprintf("%T", err)
		r.log.Error("provider runtime resource retirement failed", "module", "config", "component", "route-runtime", "route_instance_id", state.key.RouteInstanceID, "generation", state.key.Generation, "cause_type", state.retireError)
	} else {
		state.status = resourceRetired
		delete(r.resources, state.key)
		r.log.Info("provider runtime resource retired", "module", "config", "component", "route-runtime", "route_instance_id", state.key.RouteInstanceID, "generation", state.key.Generation)
	}
	stop := r.shouldStopRetireLocked()
	r.mu.Unlock()
	if stop {
		r.signalRetire()
	}
}

type retirementPanicError struct{}

func (retirementPanicError) Error() string { return "resource close panicked" }

func closeResource(owner ResourceOwner, ctx context.Context) (err error) {
	defer func() {
		if recover() != nil {
			err = retirementPanicError{}
		}
	}()
	return owner.Close(ctx)
}

func (r *Registry) shouldStopRetire() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shouldStopRetireLocked()
}

func (r *Registry) shouldStopRetireLocked() bool {
	if !r.closed || len(r.candidates) != 0 || r.pending != nil || len(r.retirePending) != 0 {
		return false
	}
	for _, state := range r.resources {
		if state.status == resourceActive || state.status == resourceRetiring {
			return false
		}
	}
	return true
}
