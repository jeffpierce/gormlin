package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type deferredStateKey struct{}
type deferredStateEvent struct {
	topic    seam.StateTopic
	scope    string
	revision int64
}

// deferredState collects notification-only signals while a local transaction
// holds lifecycle ownership. It carries no admission or reentrancy authority.
type deferredState struct {
	mu      sync.Mutex
	events  []deferredStateEvent
	finish  []func()
	active  int
	closing bool
	closed  bool
}

func deferStateNotifications(ctx context.Context) (context.Context, *deferredState) {
	batch := &deferredState{active: 1}
	return context.WithValue(ctx, deferredStateKey{}, batch), batch
}

// stateNotificationScope shares an outer transaction's collection. Delivery
// begins only after the creator and all joined scopes release their locks.
func stateNotificationScope(ctx context.Context) (context.Context, func()) {
	if batch, ok := ctx.Value(deferredStateKey{}).(*deferredState); ok && batch != nil {
		batch.mu.Lock()
		if !batch.closed {
			batch.active++
			batch.mu.Unlock()
			return ctx, stateNotificationRelease(batch, false)
		}
		batch.mu.Unlock()
	}
	ctx, batch := deferStateNotifications(ctx)
	return ctx, stateNotificationRelease(batch, true)
}

// Preserve an existing owner panic if a notification or finalizer also panics
// during its deferred release. Ordinary callback panics remain unchanged.
func stateNotificationRelease(batch *deferredState, owner bool) func() {
	var once sync.Once
	return func() {
		prior := recover()
		if prior != nil {
			defer func() { panic(prior) }()
		}
		once.Do(func() { batch.release(owner) })
	}
}

// StateNotificationScope lets a composing owner defer conversation invalidation
// callbacks until its own locks are released. It grants no admission authority.
func StateNotificationScope(ctx context.Context) (context.Context, func()) {
	return stateNotificationScope(ctx)
}

// finishAfterStateNotifications retains an owner operation through the outer
// batch's callbacks, including when this scope joined an existing collector.
func finishAfterStateNotifications(ctx context.Context, finish func()) {
	if batch, ok := ctx.Value(deferredStateKey{}).(*deferredState); ok && batch != nil {
		batch.mu.Lock()
		if !batch.closed {
			batch.finish = append(batch.finish, finish)
			batch.mu.Unlock()
			return
		}
		batch.mu.Unlock()
	}
	finish()
}

func notifyStateContext(ctx context.Context, topic seam.StateTopic, scope string, revision int64) {
	if batch, ok := ctx.Value(deferredStateKey{}).(*deferredState); ok && batch != nil {
		batch.mu.Lock()
		if batch.closed {
			batch.mu.Unlock()
			notifyState(topic, scope, revision)
			return
		}
		batch.events = append(batch.events, deferredStateEvent{topic, scope, revision})
		batch.mu.Unlock()
		return
	}
	notifyState(topic, scope, revision)
}

func notifyActivityContext(ctx context.Context, conversation string) {
	notifyStateContext(ctx, seam.StateTopicGlobalWork, seam.StateScopeGlobal, 0)
	notifyStateContext(ctx, seam.StateTopicUsage, seam.StateScopeGlobal, 0)
	notifyStateContext(ctx, seam.StateTopicConversationActivity, conversation, 0)
}

// release delivers only after the creating scope and every nested scope have
// released their own locks, including on partial writes and errors.
func (b *deferredState) release(owner bool) {
	b.mu.Lock()
	if b.closed || b.active == 0 {
		b.mu.Unlock()
		return
	}
	if owner {
		b.closing = true
	}
	b.active--
	if !b.closing || b.active != 0 {
		b.mu.Unlock()
		return
	}
	b.closed = true
	events := b.events
	finish := b.finish
	b.events = nil
	b.finish = nil
	b.mu.Unlock()
	defer func() {
		for i := len(finish) - 1; i >= 0; i-- {
			defer finish[i]()
		}
	}()
	for _, e := range events {
		notifyState(e.topic, e.scope, e.revision)
	}
}
