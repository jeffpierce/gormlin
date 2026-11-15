package jobfiles

import (
	"errors"
	"sync"
	"time"
)

// KindOperationHandoff retains a wrapper use and the exact dedicated operation
// lease. Transfer records shutdown intent; acknowledgement means the worker
// has stopped using those objects. An unresolved marker still prevents release.
type KindOperationHandoff struct {
	mu                         sync.Mutex
	store                      *Store
	op                         *KindOperation
	drain                      *kindHandoffDrain
	transferred, ready, closed bool
	done                       chan struct{}
}

type kindHandoffDrain struct {
	root     *rootAuthority
	wake     chan struct{}
	slots    map[*KindOperationHandoff]struct{}
	controls int
}

// TryBindKindOperationHandoffInto must precede effects. The caller keeps its
// slot synchronized with shutdown and establishes a cleanup defer before the
// call. Publication puts the exact handle in that slot before it can escape.
// The operation needs a dedicated lease; a live slot retains the wrapper.
func (s *Store) TryBindKindOperationHandoffInto(op *KindOperation, slot **KindOperationHandoff) error {
	if s == nil || op == nil || op.lease == nil || slot == nil || *slot != nil {
		return errors.New("kind handoff requires a store, operation and empty slot")
	}
	if !s.lifeMu.TryLock() {
		return ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed || s.rootAuthority != op.root {
		return ErrStoreClosed
	}
	l := op.lease
	if !l.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer l.mu.Unlock()
	if l.closed || l.kindHandoff || l.kindOperations != 1 || l.root != op.root {
		return ErrFinalizationChanged
	}
	r := op.root
	if !r.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer r.mu.Unlock()
	if op.closed || op.handoff != nil || r.kindOperations[op.key] != op {
		return ErrFinalizationChanged
	}
	if !r.kindHandoffMu.TryLock() {
		return ErrFinalizationBusy
	}
	defer r.kindHandoffMu.Unlock()
	d := r.kindHandoffDrain
	start := d == nil
	if start {
		d = &kindHandoffDrain{root: r, wake: make(chan struct{}, 1), slots: make(map[*KindOperationHandoff]struct{})}
	}
	if op.control && d.controls >= maxKindControlOperations {
		return ErrKindControlCapacity
	}
	if !op.control && len(d.slots)-d.controls >= maxKindOperations {
		return ErrKindOperationCapacity
	}
	h := &KindOperationHandoff{store: s, op: op, drain: d, done: make(chan struct{})}
	published, inserted, bound, counted, started := false, false, false, false, false
	defer func() {
		if !published {
			if counted {
				s.uses--
			}
			if bound {
				op.handoff = nil
				l.kindHandoff = false
			}
			if inserted {
				delete(d.slots, h)
				if op.control {
					d.controls--
				}
			}
			if start && r.kindHandoffDrain == d {
				r.kindHandoffDrain = nil
			}
			*slot = nil
			if started {
				d.signal()
			}
		}
	}()
	// No external callback is made after this assignment. The caller's slot
	// owns the exact handle through any post-publication panic.
	*slot = h
	d.slots[h] = struct{}{}
	inserted = true
	if op.control {
		d.controls++
	}
	if start {
		r.kindHandoffDrain = d
	}
	op.handoff = h
	l.kindHandoff = true
	bound = true
	s.uses++
	counted = true
	if start {
		go d.run()
		started = true
	}
	published = true
	return nil
}

// Transfer returns once the exact slot is retained by the root worker. It is
// not completion: wait on Done, and do not acknowledge until all worker use
// of the operation, pin and projection has ceased.
func (h *KindOperationHandoff) Transfer() error {
	if h == nil || !h.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.transferred = true
	h.drain.signal()
	return nil
}

// AcknowledgeRelease declares that the original worker has stopped using the
// slot. The exact unresolved marker, if any, continues to hold it.
func (h *KindOperationHandoff) AcknowledgeRelease() error {
	if h == nil || !h.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.ready = true
	if h.transferred {
		h.drain.signal()
	}
	return nil
}

func (h *KindOperationHandoff) Done() <-chan struct{} {
	if h == nil {
		return nil
	}
	return h.done
}

// TryRelease is a nonblocking exact release after acknowledgement. Busy or an
// unresolved write retains the slot, wrapper use and original root lease.
func (h *KindOperationHandoff) TryRelease() error {
	if h == nil || !h.mu.TryLock() {
		return ErrFinalizationBusy
	}
	completed := false
	defer func() {
		h.mu.Unlock()
		if completed {
			close(h.done)
		}
	}()
	if h.closed {
		return nil
	}
	if !h.ready {
		return ErrFinalizationBusy
	}
	if err := h.op.tryClose(true); err != nil {
		return err
	}
	if err := h.op.lease.TryClose(); err != nil {
		return err
	}
	if !h.store.lifeMu.TryLock() {
		return ErrFinalizationBusy
	}
	defer h.store.lifeMu.Unlock()
	r := h.drain.root
	if !r.kindHandoffMu.TryLock() {
		return ErrFinalizationBusy
	}
	delete(h.drain.slots, h)
	if h.op.control {
		h.drain.controls--
	}
	r.kindHandoffMu.Unlock()
	h.store.uses--
	h.closed = true
	completed = true
	h.drain.signal()
	return nil
}

func (d *kindHandoffDrain) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// One bounded root worker retries only transferred, acknowledged slots. It
// never performs a job effect or guesses the outcome of an uncertain write.
func (d *kindHandoffDrain) run() {
	for {
		<-d.wake
		for {
			d.root.kindHandoffMu.Lock()
			if d.root.kindHandoffDrain != d {
				d.root.kindHandoffMu.Unlock()
				return
			}
			if len(d.slots) == 0 {
				d.root.kindHandoffDrain = nil
				d.root.kindHandoffMu.Unlock()
				return
			}
			slots := make([]*KindOperationHandoff, 0, len(d.slots))
			for h := range d.slots {
				slots = append(slots, h)
			}
			d.root.kindHandoffMu.Unlock()
			busy := false
			for _, h := range slots {
				if !h.mu.TryLock() {
					busy = true
					continue
				}
				eligible := h.transferred && h.ready && !h.closed
				h.mu.Unlock()
				if eligible && h.TryRelease() != nil {
					busy = true
				}
			}
			if !busy {
				break
			}
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-d.wake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-timer.C:
			}
		}
	}
}
