package providerhost

import (
	"context"
	"sync"
)

// Explicit re-preparation has both caller and resource-owner lifetimes. Close
// cancels preparation before releasing any of the graph it is still using.
type resourceOperations struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	closing bool
	active  sync.WaitGroup
}

func newResourceOperations(parent context.Context) *resourceOperations {
	ctx, cancel := context.WithCancel(parent)
	return &resourceOperations{ctx: ctx, cancel: cancel}
}

func (r *Resources) operationOwner() *resourceOperations {
	r.operationsMu.Lock()
	defer r.operationsMu.Unlock()
	if r.operations == nil {
		r.operations = newResourceOperations(context.Background())
	}
	return r.operations
}

func (r *Resources) beginPreparation(caller context.Context) (context.Context, func(), error) {
	if caller == nil {
		return nil, nil, resourceError("context_invalid")
	}
	owner := r.operationOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.closing || owner.ctx.Err() != nil {
		return nil, nil, resourceError("resource_owner_closed")
	}
	if err := caller.Err(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(caller)
	stopOwner := context.AfterFunc(owner.ctx, cancel)
	owner.active.Add(1)
	var once sync.Once
	finish := func() {
		once.Do(func() {
			stopOwner()
			cancel()
			owner.active.Done()
		})
	}
	return ctx, finish, nil
}

func (o *resourceOperations) stop() {
	o.mu.Lock()
	o.closing = true
	o.cancel()
	o.mu.Unlock()
	o.active.Wait()
}
