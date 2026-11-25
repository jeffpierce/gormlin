package main

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// startBootBackground does, after the first window is published, the two reads
// boot used to finish before the window could open:
//
//   - the full jobs index (every file in jobs/, hundreds of megabytes on a
//     long-used profile): what lists all jobs (Jobs panel, DAG runs, goals
//     list, alerts) is answered from it, and waits for it if it comes first;
//   - the full load of the child assignments (results, publications, quiet
//     records), which every reader of the child books waits for.
//
// Boot itself needs neither: the interrupted-work settle reads the saved
// active set, and the earlier children are known by id and origin from the head
// of their files (conversation.LoadChildAdmissions).
func (w *windowStartup) startBootBackground() {
	startBootBackgroundLoads(homesJobs(w.d.homes), w.store, w.log, &w.workers)
	// Finished children from before results were stored small are cut down in the
	// background, a few minutes after boot and then every half hour.
	if w.store != nil {
		w.store.StartChildSlim(w.ctx)
		// The duplicate-send guard's command index reads every transcript once;
		// a work send that comes first starts it and waits for it.
		w.store.StartWorkCommandIndex()
	}
}

// bootJobsIndex is the one call on the jobs store the background start needs.
type bootJobsIndex interface {
	BuildIndexInBackground(trigger string) <-chan error
}

func homesJobs(l *homes.Homes) bootJobsIndex {
	if l == nil || l.Jobs == nil {
		return nil
	}
	return l.Jobs
}

func startBootBackgroundLoads(jobs bootJobsIndex, store *conversation.Store, log *slog.Logger, workers *sync.WaitGroup) {
	if jobs == nil || store == nil {
		log.Warn("boot background loads skipped", "module", "cli", "jobs_open", jobs != nil, "conversation_store_open", store != nil,
			"effect", "the jobs index and the child assignments load when something first needs them")
		return
	}
	started := time.Now()
	built := jobs.BuildIndexInBackground("boot_background")
	log.Info("boot background loads started", "module", "cli", "elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(),
		"effect", "the jobs index and the full child assignments load beside the chat; readers of either wait for it")
	workers.Add(1)
	go func() {
		defer workers.Done()
		err := <-built
		attrs := []any{"module", "cli", "stage", "jobs-index-background", "elapsed_ms", time.Since(started).Milliseconds(),
			"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(), "ok", err == nil}
		if err != nil {
			log.Warn("boot background stage failed", append(attrs, "cause", err.Error(), "effect", "listings of all jobs retry the read when they run")...)
			return
		}
		log.Info("boot background stage done", attrs...)
		// The index is in memory now: the child books load from it.
		childStarted := time.Now()
		err = store.LoadChildOrigins()
		attrs = []any{"module", "cli", "stage", "child-origins-background", "elapsed_ms", time.Since(childStarted).Milliseconds(),
			"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(), "ok", err == nil}
		if err != nil {
			log.Warn("boot background stage failed", append(attrs, "cause", err.Error(), "effect", "the next reader of the child books retries the load")...)
			return
		}
		log.Info("boot background stage done", attrs...)
	}()
}
