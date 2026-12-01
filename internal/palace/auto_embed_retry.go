package palace

// auto_embed_retry.go — Gormlin-native (Prime ruling R2, 2026-12-01; brief
// FAILURE: "embedding provider down during a save -> save succeeds, neighbor
// update pending and lands later, logged"). Before this a failed automatic
// embedding job stayed "failed" for good: runAuto only picks "queued" jobs.
// Now a retryable failure arms one retry timer per database with backoff; when
// it fires, every retryable failed job of that database is re-queued and the
// worker woken, so the vector lands on its own once the embedder is back, and
// the similarity write hook then updates the neighbor lists. An input that is
// too long fails the same way every time and stays failed. Open re-arms the
// retry for any database that still holds retryable failures.

import "time"

// autoEmbedRetryBackoff is the delay before each retry; the last one repeats.
var autoEmbedRetryBackoff = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

type autoEmbedRetry struct {
	attempt int
	timer   *time.Timer
}

func autoEmbedRetryable(job autoEmbedJob) bool {
	return job.State == "failed" && job.Cause != embeddingInputTooLongCause
}

func hasRetryableAutoEmbeds(engine *snapshotData) bool {
	for _, job := range engine.AutoEmbeds {
		if autoEmbedRetryable(job) {
			return true
		}
	}
	return false
}

// scheduleAutoRetry arms the database's retry timer unless one is armed.
func (s *IndexService) scheduleAutoRetry(database, cause string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.autoRetry == nil {
		s.autoRetry = map[string]*autoEmbedRetry{}
	}
	r := s.autoRetry[database]
	if r == nil {
		r = &autoEmbedRetry{}
		s.autoRetry[database] = r
	}
	if r.timer != nil {
		s.mu.Unlock()
		return
	}
	delay := autoEmbedRetryBackoff[min(r.attempt, len(autoEmbedRetryBackoff)-1)]
	r.attempt++
	attempt := r.attempt
	r.timer = time.AfterFunc(delay, func() { s.fireAutoRetry(database) })
	s.mu.Unlock()
	s.store.semanticDiagnostic("info", "palace automatic embedding retry", "action", "auto_embed_retry_scheduled",
		"database", database, "attempt", attempt, "retry_in_ms", delay.Milliseconds(), "cause", cause,
		"effect", "failed automatic embeddings are re-queued when the timer fires")
}

// resetAutoRetry restarts the backoff after a successful automatic embedding.
func (s *IndexService) resetAutoRetry(database string) {
	s.mu.Lock()
	if r := s.autoRetry[database]; r != nil {
		r.attempt = 0
	}
	s.mu.Unlock()
}

func (s *IndexService) fireAutoRetry(database string) {
	s.mu.Lock()
	if r := s.autoRetry[database]; r != nil {
		r.timer = nil
	}
	closed := s.closed
	s.mu.Unlock()
	if closed || s.ctx.Err() != nil {
		return
	}
	requeued, err := s.requeueFailedAuto(database)
	if err != nil {
		s.indexDiagnostic("error", "", database, "auto_retry_requeue_failed", "snapshot_save_failed")
		return
	}
	s.store.semanticDiagnostic("info", "palace automatic embedding retry", "action", "auto_embed_retry",
		"database", database, "requeued", requeued)
	if requeued > 0 {
		s.wakeAuto(database)
	}
}

// requeueFailedAuto moves every retryable failed job back to queued.
func (s *IndexService) requeueFailedAuto(database string) (int, error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return 0, err
	}
	var candidate *snapshotData
	requeued := 0
	for id, job := range engine.AutoEmbeds {
		if !autoEmbedRetryable(job) {
			continue
		}
		if candidate == nil {
			candidate = cloneSnapshot(engine)
		}
		job.State, job.Cause = "queued", ""
		candidate.AutoEmbeds[id] = job
		requeued++
	}
	if candidate == nil {
		return 0, nil
	}
	s.store.engines[database] = candidate
	if err := s.store.saveSnapshotLocked(database); err != nil {
		delete(s.store.engines, database)
		return 0, err
	}
	return requeued, nil
}
