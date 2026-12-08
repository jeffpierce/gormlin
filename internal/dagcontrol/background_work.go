package dagcontrol

import "sync"

// backgroundWork is the work a Service does that writes run files outside its
// loop: the cancellation sweep, the stops it records, the stops a Stop starts
// act-first, and each ControlDAG from before it qualifies until its fence is
// settled. Close waits for all of it, so no run file is written after Close
// returns (gormlin_bugs:632: a recordStop finished its write after the test's
// TempDir cleanup began, and Windows refused to remove jobs/dag).
type backgroundWork struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// start runs fn on its own goroutine unless the Service is closing. It reports
// whether fn was started; a caller that is refused still owns any slot it took.
func (b *backgroundWork) start(fn func()) bool {
	if !b.enter() {
		return false
	}
	go func() {
		defer b.wg.Done()
		fn()
	}()
	return true
}

// enter registers work the caller runs on its own goroutine, unless the Service
// is closing. A caller that entered calls leave when its writes are done.
func (b *backgroundWork) enter() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.wg.Add(1)
	return true
}

func (b *backgroundWork) leave() { b.wg.Done() }

// closeAndWait refuses new work and waits for what is running.
func (b *backgroundWork) closeAndWait() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.wg.Wait()
}
