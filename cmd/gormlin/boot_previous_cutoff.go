package main

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// previousCutoff is the instant before which a log record belongs to an
// earlier process, and why that instant was chosen.
type previousCutoff struct {
	at     time.Time
	source string // "profile_claimed" or "boot_started"
}

// previousSessionCutoff picks the later of this boot's start and its primary
// profile claim. A --restart-running boot starts, asks the running owner to
// quit, then waits for it to release the profile; that owner writes its
// app.restart.requested and shutdown-diag receipts in between and releases
// only after its log flush. Cutting at boot start dropped exactly those
// receipts, so an orderly restart read records_stop_without_shutdown.
// The current session's own records are excluded by session id regardless.
func previousSessionCutoff(bootStarted time.Time, instance *singleinstance.Holder) previousCutoff {
	if claimed := instance.AcquiredAt(); claimed.After(bootStarted) {
		return previousCutoff{at: claimed, source: "profile_claimed"}
	}
	return previousCutoff{at: bootStarted, source: "boot_started"}
}
