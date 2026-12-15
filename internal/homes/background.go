package homes

import (
	"sort"
	"strings"
	"sync"
)

// background is the work that writes through these homes on its own schedule,
// such as a retry of a write that failed. It belongs to the homes because the
// stores it writes to do: Close stops it before it closes them.
type background struct {
	mu      sync.Mutex
	stop    chan struct{}
	stopped bool
	running sync.WaitGroup
	next    uint64
	labels  map[uint64]string // what each running piece of work is, for a close that runs out of time
}

func (h *Homes) backgroundWork() *background {
	h.backgroundOnce.Do(func() { h.bg = &background{stop: make(chan struct{}), labels: map[uint64]string{}} })
	return h.bg
}

// Go runs fn on its own goroutine as background work of these homes. stop is
// closed when the homes start closing; fn then finishes what it is doing (a
// last attempt, say) and returns, and Close waits for it before it closes the
// stores. label says what the work is and what is left undone while it runs;
// a CloseWithin that runs out of time names every label still running, so
// the work is named even if it never gets to log. Once the homes have started
// closing, Go runs nothing and returns false, so the caller can say what that
// leaves undone.
func (h *Homes) Go(label string, fn func(stop <-chan struct{})) bool {
	if h == nil {
		return false
	}
	b := h.backgroundWork()
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return false
	}
	b.next++
	key := b.next
	b.labels[key] = label
	b.running.Add(1)
	b.mu.Unlock()
	go func() {
		defer b.running.Done()
		defer func() { b.mu.Lock(); delete(b.labels, key); b.mu.Unlock() }()
		fn(b.stop)
	}()
	return true
}

// BackgroundStillRunning is part of a close's error when background work had
// not finished by its deadline. Work names each one by its label.
type BackgroundStillRunning struct{ Work []string }

func (e *BackgroundStillRunning) Error() string {
	return "background work still running at close: " + strings.Join(e.Work, "; ")
}

// backgroundStillRunning names the background work running now, or is nil.
func (h *Homes) backgroundStillRunning() error {
	b := h.backgroundWork()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.labels) == 0 {
		return nil
	}
	work := make([]string, 0, len(b.labels))
	for _, l := range b.labels {
		work = append(work, l)
	}
	sort.Strings(work)
	return &BackgroundStillRunning{Work: work}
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
