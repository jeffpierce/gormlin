//go:build linux

package goalruntime

import (
	"time"

	"golang.org/x/sys/unix"
)

// sleepFreeNanos is CLOCK_MONOTONIC, which stops while the machine is
// suspended: goal active time does not count sleep (ruling gormlin:190).
func sleepFreeNanos() (int64, bool) {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
		return 0, false
	}
	return ts.Nano(), true
}

// suspendGap is CLOCK_BOOTTIME (suspend counted) minus CLOCK_MONOTONIC.
func suspendGap() (time.Duration, bool) {
	var boot unix.Timespec
	free, ok := sleepFreeNanos()
	if !ok || unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot) != nil {
		return 0, false
	}
	return time.Duration(boot.Nano() - free), true
}

var startSuspendGap, _ = suspendGap()

// processSlept is how long the machine was suspended since this process started.
func processSlept() time.Duration {
	gap, ok := suspendGap()
	if !ok {
		return 0
	}
	return gap - startSuspendGap
}
