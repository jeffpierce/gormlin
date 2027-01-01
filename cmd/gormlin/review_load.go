package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// startReviewLoad reads the retained review runs in the background: the sidecar
// listing, every run's file and its integrity check, the sweep that marks
// landings the last stop left running, and the landing executor's start. It is
// the one thing the review step used to do on the path to the first painted
// chat (3.4-3.9 s on a machine with 68 retained runs).
//
// Call it once, right after the host is published. Until it finishes, review
// routes and the review_/run_artifacts_ tools wait up to two seconds and then
// answer that review history is still loading (internal/review/load_gate.go);
// a request that arrives before this call starts the load itself, so a missing
// call delays review instead of disabling it. review.Host.Load logs
// "review load complete" (runs, bytes, sidecars_listed, elapsed_ms) or the real
// cause at WARN, and may be called again after a failure.
//
// After the load it starts the DAG worktree passes (worktree_sweep.go): one now,
// then on the storage settings' schedule.
func startReviewLoad(log *slog.Logger, host *review.Host, ctx context.Context, workers *dag.Store, settings seam.StorageSettingsReader) {
	if host == nil {
		return
	}
	log.Info("review load started", "module", "review")
	go func() {
		if err := host.Load(); err != nil {
			return
		}
		if workers != nil {
			runWorktreeSweeps(ctx, log, workers, settings)
		}
	}()
}
