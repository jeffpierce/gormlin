package main

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/storagesweep"
)

// installStorageSweeper composes the cleanup service and hands it to the Admin > Storage route
// (bridge.Deps.StorageSweeper), so "Run now" and the sizes reach the same sweeper the hourly pass uses.
// The sweep archives finished command jobs whose result was never detached (its rule, storagesweep archiveRule,
// refuses any job with a waiter transfer or a result delivery), finished child, DAG and goal jobs nothing uses any
// more (storageWork asks the goals, the unfinished runs and the conversation store), and idle conversations; and
// it deletes what was archived longer than the person's delete settings (0 = never). A person's manual archive is
// the path that can meet an owed result; the job lifecycle asks the command job store (RefuseArchive) on that path.
func (c *normalComposition) installStorageSweeper() {
	w, d := c.w, c.d
	sweeper, err := storagesweep.New(storagesweep.Config{
		Context: w.ctx, Jobs: d.homes.Jobs, Files: d.homes.Files, Lifecycle: w.jobFiles,
		Transcripts: w.store, Work: storageWork{files: d.homes.Jobs, store: w.store},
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
