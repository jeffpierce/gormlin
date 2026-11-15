package cef

import (
	"sync/atomic"
	"time"
)

// scheduleBoundedPump preserves CEF's idle sentinel without allowing a long
// deadline (or overflowing millisecond conversion) to suppress fallback work.
// Idle callbacks may arrive on another CEF thread: CAS cannot replace a real
// deadline published between the no-work check and arming the fallback.
func scheduleBoundedPump(dueAt *atomic.Int64, delayMS int64, now time.Time, cadence time.Duration) {
	const idleDelayMS int64 = 1<<31 - 1
	idle := delayMS == idleDelayMS
	if delayMS < 0 {
		delayMS = 0
	}
	if delayMS > int64(cadence/time.Millisecond) {
		delayMS = int64(cadence / time.Millisecond)
	}
	due := now.Add(time.Duration(delayMS) * time.Millisecond).UnixNano()
	if idle {
		dueAt.CompareAndSwap(0, due)
	} else {
		dueAt.Store(due)
	}
}
