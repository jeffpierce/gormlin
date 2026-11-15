package managedhome

import (
	"context"
	"sync"
	"time"
)

// DispatchWaiterBound limits native work waiting behind one exact home. The
// OS lock and durable marker remain the cross-process authority.
const DispatchWaiterBound = 8

type dispatchScheduler struct {
	mu      sync.Mutex
	active  bool
	waiters []*dispatchWaiter
}

type dispatchWaiter struct {
	ready   chan struct{}
	granted bool
	op      string
	trace   string
	queued  time.Time
	err     error
}

var dispatchSchedulers sync.Map // absolute managed-root + home ID -> *dispatchScheduler

func schedulerFor(root, homeID string) *dispatchScheduler {
	key := root + "\x00" + homeID
	if found, ok := dispatchSchedulers.Load(key); ok {
		return found.(*dispatchScheduler)
	}
	candidate := &dispatchScheduler{}
	found, _ := dispatchSchedulers.LoadOrStore(key, candidate)
	return found.(*dispatchScheduler)
}

func (h *Home) AcquireDispatchSlot(ctx context.Context, operationID, traceID string) (func(bool), error) {
	if h == nil || h.manager == nil {
		return nil, resourceFailure("home_missing")
	}
	if ctx == nil {
		return nil, resourceFailure("dispatch_wait_context_invalid")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := h.validatePreparedStorage(ctx); err != nil {
		return nil, err
	}
	s := schedulerFor(h.manager.root, h.storageID())
	w := &dispatchWaiter{ready: make(chan struct{}), op: boundedIdentity(operationID), trace: boundedIdentity(traceID), queued: time.Now()}
	s.mu.Lock()
	if !s.active && len(s.waiters) == 0 {
		s.active = true
		depth := 0
		s.mu.Unlock()
		h.logDispatchWait(operationID, traceID, depth, "granted", 0)
		return onceRelease(func(uncertain bool) { s.release(h, operationID, traceID, uncertain) }), nil
	}
	if len(s.waiters) >= DispatchWaiterBound {
		depth := len(s.waiters)
		s.mu.Unlock()
		h.logDispatchWait(operationID, traceID, depth, "queue_full", 0)
		return nil, resourceFailure("dispatch_wait_queue_full")
	}
	s.waiters = append(s.waiters, w)
	depth := len(s.waiters)
	s.mu.Unlock()
	h.logDispatchWait(operationID, traceID, depth, "queued", 0)

	select {
	case <-w.ready:
		if w.err != nil {
			h.logDispatchWait(operationID, traceID, 0, "cleanup_held", time.Since(w.queued))
			return nil, w.err
		}
		if err := ctx.Err(); err != nil {
			s.release(h, operationID, traceID, false)
			return nil, err
		}
		if err := h.validatePreparedStorage(ctx); err != nil {
			s.release(h, operationID, traceID, false)
			return nil, err
		}
		return onceRelease(func(uncertain bool) { s.release(h, operationID, traceID, uncertain) }), nil
	case <-ctx.Done():
		s.mu.Lock()
		for i, queued := range s.waiters {
			if queued == w {
				s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
				depth := len(s.waiters)
				s.mu.Unlock()
				h.logDispatchWait(operationID, traceID, depth, "cancelled", time.Since(w.queued))
				return nil, ctx.Err()
			}
		}
		granted := w.granted
		s.mu.Unlock()
		if granted {
			s.release(h, operationID, traceID, false)
		}
		return nil, ctx.Err()
	}
}

func (s *dispatchScheduler) release(h *Home, operationID, traceID string, uncertain bool) {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	if uncertain {
		for _, waiter := range s.waiters {
			waiter.err = resourceFailure("dispatch_home_cleanup_held")
			close(waiter.ready)
		}
		s.waiters = nil
		s.active = false
		s.mu.Unlock()
		h.logDispatchWait(operationID, traceID, 0, "cleanup_held", 0)
		return
	}
	if len(s.waiters) == 0 {
		s.active = false
		s.mu.Unlock()
		h.logDispatchWait(operationID, traceID, 0, "released", 0)
		return
	}
	next := s.waiters[0]
	s.waiters = s.waiters[1:]
	next.granted = true
	depth := len(s.waiters)
	close(next.ready)
	s.mu.Unlock()
	h.logDispatchWait(next.op, next.trace, depth, "granted", time.Since(next.queued))
}

func (h *Home) logDispatchWait(operationID, traceID string, depth int, result string, wait time.Duration) {
	if h == nil || h.manager == nil || h.manager.log == nil {
		return
	}
	h.manager.log.Info("managed native dispatch scheduler", "module", "provider.codex.managedhome", "receipt", true,
		"event", "home_wait", "operation_id", boundedIdentity(operationID), "trace_id", boundedIdentity(traceID),
		"home_id", boundedIdentity(string(h.storageID())), "wait_depth", depth, "bound", DispatchWaiterBound,
		"wait_ms", wait.Milliseconds(), "result", result)
}

func onceRelease(release func(bool)) func(bool) {
	var once sync.Once
	return func(uncertain bool) { once.Do(func() { release(uncertain) }) }
}

func boundedIdentity(value string) string {
	if len(value) > 128 {
		return value[:128]
	}
	return value
}
