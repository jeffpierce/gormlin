package dagcontrol

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type runEvidenceScan func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error)

type runEvidenceRefresh struct {
	ctx      context.Context
	scan     runEvidenceScan
	refresh  func(context.Context, seam.OpaqueID) error
	log      *slog.Logger
	failures map[seam.OpaqueID]string
	// refreshed holds, per finished run, the revision its evidence was last
	// refreshed at; such a run is not refreshed again until it changes.
	refreshed map[seam.OpaqueID]int64
}

// A separate cursor visits every retained run once, including cold-start
// history; a finished run whose evidence was refreshed is not visited again
// until its record changes, so an idle application refreshes nothing.
// No file export blocks the execution/cancellation loop or enters its backoff.
// The source owner qualifies terminal/drained resources before exporting them.
func startRunEvidenceRefresh(ctx context.Context, scan runEvidenceScan, refresh func(context.Context, seam.OpaqueID) error, log *slog.Logger) <-chan struct{} {
	if refresh == nil {
		return nil
	}
	done := make(chan struct{})
	runtime := runEvidenceRefresh{ctx: ctx, scan: scan, refresh: refresh, log: log, failures: make(map[seam.OpaqueID]string), refreshed: make(map[seam.OpaqueID]int64)}
	go func() { defer close(done); runtime.loop() }()
	return done
}

func (r *runEvidenceRefresh) loop() {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	var cursor int64
	var scanFailure string
	r.log.Info("Jobs run evidence refresh started", "source", "run_artifacts", "runs_per_scan", 25)
	defer r.log.Info("Jobs run evidence refresh stopped", "source", "run_artifacts")
	for {
		if r.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
		runs, more, err := r.scan(ctx, cursor, 25)
		cancel()
		if err != nil {
			if reason := cause(err); r.ctx.Err() == nil && reason != scanFailure {
				r.log.Warn("Jobs run evidence discovery incomplete", "source", "run_artifacts", "cause", reason, "effect", "run evidence stale")
				scanFailure = reason
			}
		} else {
			if scanFailure != "" {
				r.log.Info("Jobs run evidence discovery recovered", "source", "run_artifacts")
				scanFailure = ""
			}
			for _, run := range runs {
				if r.ctx.Err() != nil {
					return
				}
				if revision, done := r.refreshed[run.RunID]; done && revision == run.Revision && finishedRun(run.State) {
					continue
				}
				ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
				ok := r.observe(ctx, run.RunID)
				cancel()
				if ok && finishedRun(run.State) {
					r.refreshed[run.RunID] = run.Revision
				} else {
					delete(r.refreshed, run.RunID)
				}
			}
			if more && len(runs) > 0 {
				cursor = runs[len(runs)-1].Sequence
			} else {
				cursor = 0
			}
		}
		select {
		case <-r.ctx.Done():
			return
		case <-timer.C:
		}
	}
}

// observe refreshes one run's evidence and reports whether it succeeded.
func (r *runEvidenceRefresh) observe(ctx context.Context, run seam.OpaqueID) bool {
	err := r.refresh(ctx, run)
	if errors.Is(err, context.Canceled) && r.ctx.Err() != nil {
		return false
	}
	prior := r.failures[run]
	if err == nil {
		if prior != "" {
			r.log.Info("Jobs run evidence refresh recovered", "run_id", run, "source", "run_artifacts")
			delete(r.failures, run)
		}
		return true
	}
	reason := cause(err)
	if reason != prior {
		r.log.Warn("Jobs run evidence refresh incomplete", "run_id", run, "source", "run_artifacts", "cause", reason, "effect", "run evidence stale")
	}
	if len(r.failures) >= 4096 {
		clear(r.failures)
	}
	r.failures[run] = reason
	return false
}
