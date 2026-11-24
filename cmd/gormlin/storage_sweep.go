package main

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/storagesweep"
)

// installStorageSweeper composes the cleanup service and hands it to the Admin > Storage route
// (bridge.Deps.StorageSweeper), so "Run now" and the sizes reach the same sweeper the hourly pass uses.
// This release archives finished command jobs only. Without the command job store's result evidence it installs
// nothing and says why: the route then answers that cleanup is not running, and no job is ever archived without
// knowing which results are still owed.
func (c *normalComposition) installStorageSweeper() {
	w, d := c.w, c.d
	owed, ok := c.jobResults.(storagesweep.ResultOwed)
	if !ok {
		w.log.Warn("storage sweep not installed", "module", "storage", "cause", "the command job result evidence is unavailable",
			"effect", "Admin > Storage reports that cleanup is not running; nothing is archived or deleted")
		return
	}
	sweeper, err := storagesweep.New(storagesweep.Config{
		Context: w.ctx, Jobs: d.homes.Jobs, Files: d.homes.Files, Lifecycle: w.jobFiles, Owed: owed,
		Settings: d.configAuthority, Log: w.log, Pause: 2 * time.Millisecond,
	})
	if err != nil {
		w.log.Warn("storage sweep not installed", "module", "storage", "cause", err.Error(), "effect", "Admin > Storage reports that cleanup is not running; nothing is archived or deleted")
		return
	}
	c.normal.deps.StorageSweeper = sweeper
}

// startStorageSweep runs the scheduled passes (the first a few minutes after start, then hourly) on the
// window's own workers, after the chat has painted. A pass never runs on a request.
func (w *windowStartup) startStorageSweep(c *normalComposition) {
	sweeper, ok := c.normal.deps.StorageSweeper.(*storagesweep.Sweeper)
	if !ok {
		return
	}
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		sweeper.Run(w.ctx)
	}()
}
