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
	for {
		age, every := worktreeSweepPolicy(ctx, log, settings)
		if last.IsZero() || (every > 0 && time.Since(last) >= every) {
			trigger := "startup"
			if !last.IsZero() {
				trigger = "scheduled"
			}
			last = time.Now()
			if err := workers.SweepWorktrees(ctx, age, trigger); err != nil {
				if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
					log.InfoContext(ctx, "DAG worktree sweep stopped", "module", "dag", "trigger", trigger, "cause", err.Error())
				} else {
					log.ErrorContext(ctx, "DAG startup worktree sweep deferred", "module", "dag", "trigger", trigger, "cause", err.Error(),
						"effect", "worktrees are checked again at the next pass")
				}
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
func worktreeSweepPolicy(ctx context.Context, log *slog.Logger, settings seam.StorageSettingsReader) (age, every time.Duration) {
	if settings == nil {
		return 0, seam.DefaultWorktreeCleanupEveryHours * time.Hour
	}
	read, err := settings.ReadStorageSettings(ctx)
	if err != nil {
		log.ErrorContext(ctx, "DAG worktree sweep settings unreadable", "module", "dag", "cause", err.Error(), "effect", "this pass runs without the age policy")
		return 0, seam.DefaultWorktreeCleanupEveryHours * time.Hour
	}
	return time.Duration(read.DeleteFinishedWorktreesAfterHours) * time.Hour, time.Duration(read.WorktreeCleanupEveryHours) * time.Hour
}
