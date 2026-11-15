package main

import (
	"context"
	"sync"
)

func (r *shellRecovery) workClosing() bool {
	r.mu.Lock()
	held := r.paused || r.closed
	r.mu.Unlock()
	return held || r.closing()
}

func (r *shellRecovery) retainWorkerLocked() func() {
	r.workers++
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			r.finishWorkerLocked()
			r.mu.Unlock()
		})
	}
}

func (r *shellRecovery) finishWorkerLocked() {
	r.workers--
	if r.workersChanged != nil {
		close(r.workersChanged)
	}
	r.workersChanged = make(chan struct{})
}

func (r *shellRecovery) startWorker(a *shellRecoveryAttempt, fn func()) {
	r.mu.Lock()
	if r.paused || r.closed || a.epoch != r.epoch {
		r.mu.Unlock()
		return
	}
	finish := r.retainWorkerLocked()
	r.mu.Unlock()
	go func() { defer finish(); fn() }()
}

func (r *shellRecovery) stopDeadlineLocked(a *shellRecoveryAttempt) {
	if a.deadline != nil && a.deadline.Stop() && a.deadlineDone != nil {
		r.finishWorkerLocked() // Stop=true proves its callback will not run.
		a.deadlineDone = nil
	}
}

// Admission is fenced before observing the return of already-started reload,
// alert and timer bodies. The wait budget does not cancel their ownership.
func (r *shellRecovery) suspend(ctx context.Context, permanent bool) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if !r.paused {
		r.epoch++
	}
	r.paused = true
	r.closed = r.closed || permanent
	if r.pending != nil {
		r.pending.cancel()
		r.stopDeadlineLocked(r.pending)
		r.pending = nil
	}
	r.mu.Unlock()
	for {
		r.mu.Lock()
		if r.workersChanged == nil {
			r.workersChanged = make(chan struct{})
		}
		idle, changed := r.workers == 0, r.workersChanged
		r.mu.Unlock()
		if idle {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

}

func (r *shellRecovery) resume() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.closed {
		r.paused = false
	}
	r.mu.Unlock()
}
