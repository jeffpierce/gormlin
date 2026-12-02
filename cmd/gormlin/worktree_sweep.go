package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// worktreeSweepRecheck is how often the loop re-reads the storage settings to
// see whether the next worktree pass is due, so an edited interval applies
// within minutes without a restart.
const worktreeSweepRecheck = 5 * time.Minute

// runWorktreeSweeps runs the DAG worktree pass once now (after review load)
// and then every worktree_cleanup_every_hours (0 = only at startup), with
// delete_finished_worktrees_after_hours as its age policy. Both come from the
// storage settings (gormlin.json "storage" or Admin > Storage), read before
// every pass. Each pass logs one INFO receipt, "DAG worktree sweep complete"
// (internal/dag/worktree_sweep.go).
func runWorktreeSweeps(ctx context.Context, log *slog.Logger, workers *dag.Store, settings seam.StorageSettingsReader) {
	var last time.Time
	var settingsFailure, sweepFailure sweepFailureStreak
	var history dag.WorktreeSweepHistory
	for {
		if ctx.Err() != nil {
			return
		}
		age, every := worktreeSweepPolicy(ctx, log, settings, &settingsFailure)
		if last.IsZero() || (every > 0 && time.Since(last) >= every) {
			trigger := "startup"
			if !last.IsZero() {
				trigger = "scheduled"
			}
			last = time.Now()
			err := history.Sweep(ctx, workers, age, trigger)
			if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
				log.InfoContext(ctx, "DAG worktree sweep stopped", "module", "dag", "trigger", trigger, "cause", err.Error())
			} else {
				sweepFailure.observe(ctx, log, err, "DAG startup worktree sweep deferred", "DAG worktree sweep recovered",
					"trigger", trigger, "effect", "worktrees are checked again at the next pass")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(worktreeSweepRecheck):
		}
	}
}

// worktreeSweepPolicy reads the two settings. Unreadable settings turn the age
// policy off for this pass (the older, narrower rules still run) and say why.
func worktreeSweepPolicy(ctx context.Context, log *slog.Logger, settings seam.StorageSettingsReader, failures *sweepFailureStreak) (age, every time.Duration) {
	if settings == nil {
		return 0, seam.DefaultWorktreeCleanupEveryHours * time.Hour
	}
	read, err := settings.ReadStorageSettings(ctx)
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		log.InfoContext(ctx, "DAG worktree sweep settings read stopped", "module", "dag", "cause", err.Error())
	} else {
		failures.observe(ctx, log, err, "DAG worktree sweep settings unreadable", "DAG worktree sweep settings recovered",
			"effect", "this pass runs without the age policy")
	}
	if err != nil {
		return 0, seam.DefaultWorktreeCleanupEveryHours * time.Hour
	}
	return time.Duration(read.DeleteFinishedWorktreesAfterHours) * time.Hour, time.Duration(read.WorktreeCleanupEveryHours) * time.Hour
}

// sweepFailureStreak gives an actual break one ERROR, then reports every
// unsuccessful recheck at INFO, regardless of whether the cause text changes.
type sweepFailureStreak struct{ failures int }

func (s *sweepFailureStreak) observe(ctx context.Context, log *slog.Logger, err error, failed, recovered string, detail ...any) {
	if err == nil {
		if s.failures > 0 {
			log.InfoContext(ctx, recovered, "module", "dag", "failures", s.failures)
			s.failures = 0
		}
		return
	}
	s.failures++
	level := slog.LevelInfo
	if s.failures == 1 {
		level = slog.LevelError
	}
	fields := []any{"module", "dag", "cause", err.Error(), "failures", s.failures}
	log.Log(ctx, level, failed, append(fields, detail...)...)
}
