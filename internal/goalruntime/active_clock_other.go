//go:build !windows && !linux

package goalruntime

import "time"

// Other systems have no sleep-free clock wired here; active time uses Go's
// monotonic clock, whose behaviour across sleep is the platform's.
func sleepFreeNanos() (int64, bool) { return 0, false }

func processSlept() time.Duration { return 0 }
