package main

// startAfterPublish starts everything that was taken off the path to the first
// painted chat. The page has just been told the host is ready (postNormal), so
// these only compete with the chat for disk and CPU after it can paint:
//
//   - the browser's paint gate starts its timeout, and the browser's phase B
//     (restore_tabs, initial_navigation, ready) waits on it (browser_startup_deferred.go);
//   - the jobs index and the full child assignments load (cmd/gormlin/boot_background.go);
//   - the review history loads (cmd/gormlin/review_load.go);
//   - the job-result recovery pass reads the parent transcripts of finished jobs
//     (jobcomposition.go).
//
// The pumps that wait on publishedCh (dagcontrol, workexecution, the goal check-in
// loop, recoverGoalContinuations) are not started here: they still start when
// the whole composition has published. Each goroutine logs its own outcome.
func (w *windowStartup) startAfterPublish(normal *windowNormal, c *normalComposition) {
	if gate := normal.browser.startupState.paint; gate != nil {
		gate.Arm()
	}
	w.log.Info("window after-publish work started", "module", "cli",
		"browser_phase_b_deferred", normal.browser.startupDeferred(),
		"conversation_id", string(w.d.standing.ConversationID),
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	if normal.browser.startupDeferred() {
		w.workers.Add(1)
		go func() { defer w.workers.Done(); normal.browser.runDeferredStartup(w.ctx) }()
	}
	w.startBootBackground() // jobs index + full child assignments (boot_background.go)
	startReviewLoad(w.log, normal.review)
	if c.jobResults != nil {
		w.workers.Add(1)
		go func() {
			defer w.workers.Done()
			recoverCommandJobResults(w.ctx, c.jobResults, w.log)
		}()
	}
}
