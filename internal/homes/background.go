package homes

import "sync"

// background is the work that writes through these homes on its own schedule,
// such as a retry of a write that failed. It belongs to the homes because the
// stores it writes to do: Close stops it before it closes them.
type background struct {
	mu      sync.Mutex
	stop    chan struct{}
	stopped bool
	running sync.WaitGroup
}

func (h *Homes) backgroundWork() *background {
	h.backgroundOnce.Do(func() { h.bg = &background{stop: make(chan struct{})} })
	return h.bg
}

// Go runs fn on its own goroutine as background work of these homes. stop is
// closed when the homes start closing; fn then finishes what it is doing (a
// last attempt, say) and returns, and Close waits for it before it closes the
// stores. Once the homes have started closing, Go runs nothing and returns
// false, so the caller can say what that leaves undone.
func (h *Homes) Go(fn func(stop <-chan struct{})) bool {
	if h == nil {
		return false
	}
	b := h.backgroundWork()
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return false
	}
	b.running.Add(1)
	b.mu.Unlock()
	go func() {
		defer b.running.Done()
		fn(b.stop)
	}()
	return true
}

// stopBackground tells the background work to stop and waits for it. It is
// one-way: closing homes take no new background work, even if the close of a
// store is then refused and retried.
func (h *Homes) stopBackground() {
	b := h.backgroundWork()
	b.mu.Lock()
	if !b.stopped {
		b.stopped = true
		close(b.stop)
	}
	b.mu.Unlock()
	b.running.Wait()
}
