//go:build windows

package goalruntime

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Go's monotonic clock on Windows is the interrupt time, which keeps running
// while the machine sleeps or hibernates. Goal active time does not count
// sleep (ruling gormlin:190), so it reads the unbiased interrupt time instead.
var queryUnbiasedInterruptTime = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryUnbiasedInterruptTime")

// sleepFreeNanos is nanoseconds of host uptime without sleep or hibernation.
// ok is false when the clock cannot be read.
func sleepFreeNanos() (int64, bool) {
	if queryUnbiasedInterruptTime.Find() != nil {
		return 0, false
	}
	var ticks uint64 // 100 ns units
	if r, _, _ := queryUnbiasedInterruptTime.Call(uintptr(unsafe.Pointer(&ticks))); r == 0 {
		return 0, false
	}
	return int64(ticks) * 100, true
}

var startMonotonic = time.Now()
var startSleepFree, _ = sleepFreeNanos()

// processSlept is how long the machine slept since this process started: Go's
// monotonic clock (sleep counted) minus the sleep-free clock over that span.
func processSlept() time.Duration {
	free, ok := sleepFreeNanos()
	if !ok {
		return 0
	}
	return time.Since(startMonotonic) - time.Duration(free-startSleepFree)
}
