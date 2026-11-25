package goalruntime

import (
	"sync/atomic"
	"time"
)

// processStart is when this process started, on the wall and monotonic clocks.
var processStart = time.Now()

// sleepFreeOK is decided once, so one process never mixes two clock origins.
var _, sleepFreeOK = sleepFreeNanos()

var lastActiveNanos atomic.Int64

// activeNanos reads the clock goal active time is measured on: one that stops
// while the machine sleeps and ignores wall-clock changes. A failed read after a
// good one repeats the last value, so no time is counted for it.
func activeNanos() int64 {
	if !sleepFreeOK {
		return int64(time.Since(processStart))
	}
	if n, ok := sleepFreeNanos(); ok {
		lastActiveNanos.Store(n)
		return n
	}
	return lastActiveNanos.Load()
}

// processClockStep is how far the wall clock was moved since this process
// started: the wall-clock span minus the monotonic span.
func processClockStep() time.Duration {
	return time.Now().Round(0).Sub(processStart.Round(0)) - time.Since(processStart)
}
