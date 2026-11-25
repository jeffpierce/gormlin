package dagcontrol

import (
	"context"
	"time"
)

// runEvidenceAwait returns when the retained job history a run's evidence is built from has been read into memory. It
// reports how many archived jobs were unread when it began and how many still were when it returned.
type runEvidenceAwait func(context.Context) (unread, left int, err error)

// awaitSources holds a sweep until the archived command jobs are in memory. A run's evidence lists its command
// jobs, including archived ones; read cold, that is every archived job file (11,916 on Jeff's install, about ninety
// seconds after start) under the ten-second bound of each run's refresh, so every run's refresh timed out and was
// retried, a warning each, for as long as the archive took. The sweep now waits once, with no deadline, on the one
// warm-up that reads the archive, and logs the wait. It reports false only when the service is stopping.
func (r *runEvidenceRefresh) awaitSources() bool {
	if r.await == nil {
		return true
	}
	began := time.Now()
	unread, left, err := r.await(r.ctx)
	waited := time.Since(began).Milliseconds()
	switch {
	case r.ctx.Err() != nil:
		return false
	case err != nil:
		r.log.Warn("Jobs run evidence refresh could not wait for the archived job index", "source", "run_artifacts", "wait_ms", waited, "cause", cause(err),
			"effect", "refreshing now; a run whose archived jobs are not read yet is retried at backoff")
	case left > 0:
		r.log.Warn("Jobs run evidence refresh found archived jobs it could not read", "source", "run_artifacts", "unread_at_start", unread, "unread_left", left, "wait_ms", waited,
			"effect", "refreshing now; those jobs are missing from run evidence until the next sweep")
	case unread > 0 || waited >= 1000:
		r.log.Info("Jobs run evidence refresh waited for the archived job index", "source", "run_artifacts", "unread_at_start", unread, "wait_ms", waited,
			"effect", "sweep starts now with every archived job in memory")
	}
	return true
}

// sweepTally is what one sweep did. Each refreshed run re-reads its conversations and exports a transcript copy
// whenever one changed (runartifacts: "run transcript evidence exported"), so runs_refreshed is the number to
// compare with the export lines.
type sweepTally struct{ refreshed, failed, skipped int }

// logSweep writes the sweep's one line when it refreshed or failed a run; a sweep that only skipped finished
// runs is the idle case and stays silent.
func (r *runEvidenceRefresh) logSweep(began time.Time) {
	if r.tally.refreshed+r.tally.failed == 0 || r.ctx.Err() != nil {
		return
	}
	r.log.Info("Jobs run evidence sweep finished", "source", "run_artifacts", "woken_by", r.woken, "runs_refreshed", r.tally.refreshed,
		"runs_failed", r.tally.failed, "runs_skipped_finished", r.tally.skipped, "elapsed_ms", time.Since(began).Milliseconds())
}
