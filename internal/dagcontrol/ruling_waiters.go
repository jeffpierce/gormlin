package dagcontrol

import "sync"

// rulingWaiters are the workers parked until the operator rules on their hold. A hold and its ruling live in
// the run's file, so each waiter re-reads its hold when a run file is written instead of on a clock.
type rulingWaiters struct {
	mu    sync.Mutex
	next  int
	chans map[int]chan struct{}
}

// watch returns a channel told of every run write from now on, and the function that stops it.
func (w *rulingWaiters) watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	w.mu.Lock()
	if w.chans == nil {
		w.chans = map[int]chan struct{}{}
	}
	w.next++
	id := w.next
	w.chans[id] = ch
	w.mu.Unlock()
	return ch, func() {
		w.mu.Lock()
		delete(w.chans, id)
		w.mu.Unlock()
	}
}

// wake tells every waiter that a run file changed, with a non-blocking send.
func (w *rulingWaiters) wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, ch := range w.chans {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
