package onboardinglocal

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	errStateDeliveryBusy    = errors.New("local model state delivery is busy; retry before starting work")
	errStateDeliveryFull    = errors.New("local model state delivery capacity is full; retry before starting work")
	errStateDeliveryClosing = errors.New("local model state delivery is closing")
)

// One separately reserved empty scope remains distinct from every operation
// scope. The capacity bounds distinct nonempty scope entries, including dirty
// entries whose producers have already released their leases.
const setupStateScopeCapacity = 256

type stateDeliveryEntry struct {
	scope    string
	refs     atomic.Int64
	dirty    atomic.Bool
	inFlight bool // guarded by stateNotifier.mu
}

type stateDeliveryBinding struct {
	sink             seam.StateChangeSink
	panicReported    atomic.Bool
	rejectedReported atomic.Bool
}

type stateNotifier struct {
	mu            sync.Mutex
	log           *slog.Logger
	capacity      int
	entries       map[string]*stateDeliveryEntry
	slots         []*stateDeliveryEntry
	cursor        int
	binding       *stateDeliveryBinding
	closing       atomic.Bool
	wake          chan struct{}
	done          chan struct{}
	global        *stateScopeLease
	saturated     atomic.Uint64
	closeTimeouts atomic.Uint64
}

// Each lease is a producer's claim on one exact scope. The high bit fences
// release; low bits count concurrent marks so retirement cannot overtake one.
type stateScopeLease struct {
	owner *stateNotifier
	entry *stateDeliveryEntry
	state atomic.Uint64
}

const stateLeaseReleased = uint64(1) << 63

func newStateNotifier(log *slog.Logger, capacity int) *stateNotifier {
	if capacity < 1 || capacity > 4096 {
		panic("invalid local model state delivery capacity")
	}
	n := &stateNotifier{log: log, capacity: capacity, entries: make(map[string]*stateDeliveryEntry),
		slots: make([]*stateDeliveryEntry, capacity+1), wake: make(chan struct{}, 1), done: make(chan struct{})}
	e := &stateDeliveryEntry{scope: ""}
	e.refs.Store(1)
	n.slots[0] = e
	n.global = &stateScopeLease{owner: n, entry: e}
	go n.run()
	return n
}

// TryReserve must precede a producer's first mutation or effect. Reusing a
// scope increments its ownership even when every distinct-scope slot is full.
func (n *stateNotifier) TryReserve(scope string) (*stateScopeLease, error) {
	if n == nil || scope == "" || !n.mu.TryLock() {
		return nil, errStateDeliveryBusy
	}
	if n.closing.Load() {
		n.mu.Unlock()
		return nil, errStateDeliveryClosing
	}
	if e := n.entries[scope]; e != nil {
		e.refs.Add(1)
		n.mu.Unlock()
		return &stateScopeLease{owner: n, entry: e}, nil
	}
	if len(n.entries) >= n.capacity {
		n.saturated.Add(1)
		n.mu.Unlock()
		n.signal()
		return nil, errStateDeliveryFull
	}
	e := &stateDeliveryEntry{scope: scope}
	e.refs.Store(1)
	for i := 1; i < len(n.slots); i++ {
		if n.slots[i] == nil {
			n.slots[i] = e
			break
		}
	}
	n.entries[scope] = e
	n.mu.Unlock()
	return &stateScopeLease{owner: n, entry: e}, nil
}

// Mark never waits for an owner, path, queue, or sink lock. A successful
// mark is retained until the exact scope is delivered to the current sink.
func (l *stateScopeLease) Mark() bool {
	if l == nil || l.owner == nil || l.entry == nil {
		return false
	}
	for {
		v := l.state.Load()
		if v&stateLeaseReleased != 0 || v == stateLeaseReleased-1 {
			return false
		}
		if l.state.CompareAndSwap(v, v+1) {
			break
		}
	}
	l.entry.dirty.Store(true)
	if l.state.Add(^uint64(0)) == stateLeaseReleased {
		l.entry.refs.Add(-1)
	}
	l.owner.signal()
	return true
}

// Release ends one producer's lifetime. A concurrent accepted Mark finishes
// before the shared scope reference is retired; delivery itself may outlive it.
func (l *stateScopeLease) Release() {
	if l == nil || l.owner == nil || l.entry == nil {
		return
	}
	for {
		v := l.state.Load()
		if v&stateLeaseReleased != 0 {
			return
		}
		if l.state.CompareAndSwap(v, v|stateLeaseReleased) {
			if v == 0 {
				l.entry.refs.Add(-1)
			}
			l.owner.signal()
			return
		}
	}
}

func (n *stateNotifier) MarkGlobal() bool {
	return n != nil && n.global.Mark()
}

// SetSink carries pending and still-owned scopes to a replacement generation.
// In-flight work cannot acknowledge the replacement's delivery.
func (n *stateNotifier) SetSink(sink seam.StateChangeSink) {
	if n == nil {
		return
	}
	n.mu.Lock()
	resync := n.binding != nil
	if sink == nil {
		n.binding = nil
	} else {
		n.binding = &stateDeliveryBinding{sink: sink}
	}
	for _, e := range n.slots {
		if e != nil && (e.inFlight || e.dirty.Load() || (resync && e.refs.Load() > 0)) {
			e.dirty.Store(true)
		}
	}
	n.mu.Unlock()
	n.signal()
}

// BeginClose rejects new producers while existing leases remain markable.
func (n *stateNotifier) BeginClose() {
	if n == nil {
		return
	}
	n.closing.Store(true)
	n.signal()
}

// FinishProducers may run only after the owner proves no later global marks
// are possible. Existing exact-scope leases retain their independent lifetime.
func (n *stateNotifier) FinishProducers() {
	if n != nil {
		n.global.Release()
	}
}

// CloseWithin never abandons a blocked sink or pending scope. False means the
// same worker and all retained entries remain owned and delivery is unconfirmed.
func (n *stateNotifier) CloseWithin(ctx context.Context) bool {
	if n == nil {
		return true
	}
	if ctx == nil {
		return false
	}
	n.BeginClose()
	select {
	case <-n.done:
		return true
	default:
	}
	select {
	case <-n.done:
		return true
	case <-ctx.Done():
		n.closeTimeouts.Add(1)
		n.signal()
		return false
	}
}

func (n *stateNotifier) signal() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}
