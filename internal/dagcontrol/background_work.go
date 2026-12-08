package dagcontrol

import "sync"

// backgroundWork is the goroutines a Service starts off its loop that write
// run files: the cancellation sweep, the stops it records, and the stops a
// Stop starts act-first. Close waits for them, so no run file is written after
// Close returns (gormlin_bugs:632: a recordStop finished its write after the
// test's TempDir cleanup began, and Windows refused to remove jobs/dag).
type backgroundWork struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// start runs fn on its own goroutine unless the Service is closing. It reports
// whether fn was started; a caller that is refused still owns any slot it took.
func (b *backgroundWork) start(fn func()) bool {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return false
	}
	b.wg.Add(1)
	b.mu.Unlock()
	go func() {
		defer b.wg.Done()
		fn()
	}()
	return true
}

// closeAndWait refuses new work and waits for what is running.
func (b *backgroundWork) closeAndWait() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.wg.Wait()
}
