package dagcontrol

import (
	"context"
	"log/slog"
	"sort"
	"strings"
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

// RunEvidenceOutcome is what one run's refresh did (runartifacts.RefreshOutcome, adapted by composition).
type RunEvidenceOutcome struct {
	Unchanged      bool   // the run ended and its evidence, recorded on disk at an earlier start, is at its current revision
	Bytes          int64  // bytes the refresh copied
	Recorded       bool   // the run ended and its evidence record was written
	Pending        string // why a run that ended was not recorded; it is exported again at the next start
	JobsNotReached int    // output jobs not reached; -1 means interrupted enumeration made the count unknown
}

// sweepTally is what one sweep did. considered is every run the scan returned; skipped is a finished run this
// process already refreshed at its revision; unchanged is a finished run whose evidence an earlier start recorded at
// its revision (nothing read or copied); exported is a run whose evidence was read and copied where it changed
// (runartifacts: "run transcript evidence exported" per copy); notRecorded is the part of exported that ended but
// left something pending (runartifacts: "run evidence not recorded" names the cause).
type sweepTally struct {
	considered, skipped, unchanged, exported, notRecorded, failed int
	stoppedRuns                                                   int // refresh callbacks reached and ended by a per-run context cancellation or deadline
	jobsNotReached                                                int
	jobsNotReachedUnknown                                         bool
	stopCause                                                     string
	stopCauses                                                    map[string]struct{}
	complete                                                      bool
	bytes                                                         int64
}

func (t *sweepTally) count(o RunEvidenceOutcome) {
	if o.Unchanged {
		t.unchanged++
		return
	}
	t.exported++
	t.bytes += o.Bytes
	if o.Pending != "" {
		t.notRecorded++
	}
}

func (t *sweepTally) addStopCause(cause string) {
	if t.stopCauses == nil {
		t.stopCauses = make(map[string]struct{})
	}
	t.stopCauses[cause] = struct{}{}
	causes := make([]string, 0, len(t.stopCauses))
	for item := range t.stopCauses {
		causes = append(causes, item)
	}
	sort.Strings(causes)
	t.stopCause = strings.Join(causes, ",")
}

// logSweep writes the sweep's receipt: always for the catch-up sweep at start, and for a later sweep when it
// read any run. A sweep that only skipped finished runs is the idle case and stays silent.
func (r *runEvidenceRefresh) logSweep(began time.Time) {
	t := r.tally
	if r.ctx.Err() != nil {
		return
	}
	if t.stoppedRuns == 0 {
		if t.complete && r.stopSweeps > 0 {
			r.log.Info("run evidence sweep recovered", "receipt", true, "source", "run_artifacts", "recovered", true, "prior_consecutive_sweeps", r.stopSweeps,
				"effect", "a complete pass had no run refresh stopped by its 10 second budget")
		}
		r.stopStarted, r.stopSweeps, r.stopWarned, r.stopCause = time.Time{}, 0, false, ""
	}
	if t.stoppedRuns > 0 && r.stopCause != "" && r.stopCause != t.stopCause {
		r.stopStarted, r.stopSweeps, r.stopWarned = time.Time{}, 0, false
	}
	if r.ctx.Err() != nil || (!t.complete && t.stoppedRuns == 0) ||
		(r.woken != "catch_up" && t.unchanged+t.exported+t.failed == 0 && t.stoppedRuns == 0 && (r.stopSweeps == 0 || !t.complete)) {
		return
	}
	if t.stoppedRuns > 0 {
		r.stopCause = t.stopCause
		if r.stopSweeps == 0 {
			r.stopStarted = time.Now()
		}
		r.stopSweeps++
		elapsed := time.Since(r.stopStarted)
		level := slog.LevelInfo
		if r.stopWarned {
			level = slog.LevelDebug
		} else if r.stopSweeps >= 3 || elapsed >= 30*time.Second {
			level, r.stopWarned = slog.LevelWarn, true
		}
		r.log.Log(context.Background(), level, "run evidence sweep incomplete", "receipt", true, "source", "run_artifacts", "woken_by", r.woken,
			"cause", t.stopCause, "runs_stopped", t.stoppedRuns, "jobs_not_reached", t.jobsNotReached,
			"jobs_not_reached_known", !t.jobsNotReachedUnknown, "per_run_deadline_ms", runEvidenceBudget.Milliseconds(),
			"consecutive_sweeps", r.stopSweeps, "elapsed_ms", elapsed.Milliseconds(), "retry", "next evidence sweep", "sweep_elapsed_ms", time.Since(began).Milliseconds())
		return
	}
	r.log.Info("Jobs run evidence sweep finished", "receipt", true, "source", "run_artifacts", "woken_by", r.woken, "runs_considered", t.considered,
		"runs_skipped_unchanged", t.unchanged, "runs_skipped_finished", t.skipped, "runs_exported", t.exported, "runs_not_recorded", t.notRecorded,
		"runs_failed", t.failed, "bytes", t.bytes, "elapsed_ms", time.Since(began).Milliseconds())
}
