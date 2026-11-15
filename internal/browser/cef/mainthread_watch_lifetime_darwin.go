//go:build darwin

package cef

import "sync"

// The watchdog goroutine and the main-thread turn are different bodies. A
// startup task can publish Host.Retired before its watch.end logging returns.
type mainThreadBodyRetirement struct {
	mu          sync.Mutex
	turns       int
	runReturned bool
	joined      bool
}

// One claim covers the entire selected turn: task/native call, watch.end,
// nested tracking callbacks, tracking receipts and autorelease cleanup. This
// is a final diagnostic/dependency join, never a native-shutdown precondition.
func (w *mainThreadWatch) retainBody() func() {
	if w == nil {
		return nil
	}
	w.retirement.mu.Lock()
	if w.stopped.Load() {
		w.retirement.mu.Unlock()
		return nil
	}
	w.retirement.turns++
	w.retirement.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			w.retirement.mu.Lock()
			w.retirement.turns--
			w.closeJoinedLocked()
			w.retirement.mu.Unlock()
		})
	}
}

func (w *mainThreadWatch) watchRunReturned() {
	w.retirement.mu.Lock()
	w.stopped.Store(true)
	w.retirement.runReturned = true
	w.closeJoinedLocked()
	w.retirement.mu.Unlock()
}

func (w *mainThreadWatch) closeJoinedLocked() {
	if w.retirement.runReturned && w.retirement.turns == 0 && !w.retirement.joined {
		w.retirement.joined = true
		close(w.done)
	}
}
