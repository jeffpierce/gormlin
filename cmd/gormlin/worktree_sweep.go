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
	var policy worktreeSweepSettings
	var sweepFailure sweepFailureStreak
	var history dag.WorktreeSweepHistory
	for {
		if ctx.Err() != nil {
			return
		}
		age, every := policy.read(ctx, log, settings)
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
				effect := "worktrees are checked again at the next pass"
				if every == 0 {
					effect = "startup-only cleanup has no scheduled retry; restart or enable scheduled cleanup"
				}
				sweepFailure.observe(ctx, log, time.Now(), err, every == 0, "DAG startup worktree sweep deferred",
					"DAG worktree sweep recovered", "trigger", trigger, "effect", effect)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(worktreeSweepRecheck):
		}
	}
}

// worktreeSweepSettings keeps the last successful policy through transient
// read failures. Startup without a saved policy uses the conservative defaults.
type worktreeSweepSettings struct {
	age, every time.Duration
	known      bool
	failures   sweepFailureStreak
}

func (p *worktreeSweepSettings) read(ctx context.Context, log *slog.Logger, settings seam.StorageSettingsReader) (age, every time.Duration) {
	if !p.known {
		p.every = seam.DefaultWorktreeCleanupEveryHours * time.Hour
	}
	if settings == nil {
		return p.age, p.every
	}
	read, err := settings.ReadStorageSettings(ctx)
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		log.InfoContext(ctx, "DAG worktree sweep settings read stopped", "module", "dag", "cause", err.Error())
		return p.age, p.every
	}
	effect := "using default worktree cleanup settings until settings can be read"
	if p.known {
		effect = "using last successful worktree cleanup settings until settings can be read"
	}
	p.failures.observe(ctx, log, time.Now(), err, false, "DAG worktree sweep settings unreadable", "DAG worktree sweep settings recovered",
		"effect", effect)
	if err == nil {
		p.age = time.Duration(read.DeleteFinishedWorktreesAfterHours) * time.Hour
		p.every = time.Duration(read.WorktreeCleanupEveryHours) * time.Hour
		p.known = true
	}
	return p.age, p.every
}

// sweepFailureStreak reports retryable failures at INFO until the third
// failed observation or 30 seconds into a streak, then WARNS once. A pass
// without an automatic retry has actually broken and is an ERROR.
type sweepFailureStreak struct {
	failures        int
	started         time.Time
	warned          bool
	noRetryReported bool
}

func (s *sweepFailureStreak) observe(ctx context.Context, log *slog.Logger, at time.Time, err error, noRetry bool, failed, recovered string, detail ...any) {
	if err == nil {
		if s.failures > 0 {
			log.InfoContext(ctx, recovered, "module", "dag", "failures", s.failures)
			*s = sweepFailureStreak{}
		}
		return
	}
	if s.failures == 0 {
		s.started = at
	}
	s.failures++
	level := slog.LevelInfo
	if noRetry {
		if !s.noRetryReported {
			level = slog.LevelError
			s.noRetryReported = true
		}
	} else if !s.warned && (s.failures >= 3 || at.Sub(s.started) >= 30*time.Second) {
		level = slog.LevelWarn
		s.warned = true
	}
	fields := []any{"module", "dag", "cause", err.Error(), "failures", s.failures}
	log.Log(ctx, level, failed, append(fields, detail...)...)
}
