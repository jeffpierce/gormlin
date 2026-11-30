package jobfiles

import "time"

// lockSlow is when a hold of the jobs-home mutex is logged as a warning: every reader and every control write of
// every job waits behind it for that long.
const lockSlow = 50 * time.Millisecond

// lockNoted is the least wait or hold that is logged at all (Debug), so a quick placement check is not a log line
// (and a Windows clock tick is not mistaken for a slow hold).
const lockNoted = 5 * time.Millisecond

// lockFor takes the jobs-home mutex for site and returns the function that releases it. Releasing it logs the
// receipt (lockReceipt) after the mutex is free: a log handler may list jobs.
func (s *Store) lockFor(site string) (unlock func()) {
	asked := time.Now()
	s.mu.Lock()
	got := time.Now()
	return func() {
		held := time.Since(got)
		s.mu.Unlock()
		s.lockReceipt(site, got.Sub(asked), held)
	}
}

// lockReceipt says how long one caller waited for the jobs-home mutex and, separately, how long it then held it,
// and for what (site) on whose behalf (caller). A hold over lockSlow is an INFO receipt naming the holder, never
// a warning: Jeff ruled (Mon 2026-11-30 10:11 PT, prime:496) that lock holds reach the log and metrics only,
// never Diagnostics, at any threshold - he cannot act on them. The caller must not hold mu.
func (s *Store) lockReceipt(site string, wait, held time.Duration) {
	switch {
	case held > lockSlow:
		s.log.Info("jobs home lock held long", "receipt", true, "module", "jobs", "site", site, "caller", callerOutsideJobfiles(),
			"lock_wait_us", wait.Microseconds(), "lock_held_us", held.Microseconds(),
			"effect", "every other job read and write, control writes included, waited for this hold")
	case held >= lockNoted || wait >= lockNoted:
		s.log.Debug("jobs home lock held", "module", "jobs", "site", site, "caller", callerOutsideJobfiles(),
			"lock_wait_us", wait.Microseconds(), "lock_held_us", held.Microseconds())
	}
}
