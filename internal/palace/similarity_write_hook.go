package palace

// similarity_write_hook.go — Gormlin-native. The Store announces every
// committed database write through databaseWritten (agents_changes.go); this
// file turns that announcement into a background catch-up of the in-memory
// similarity state, so a read right after a write finds neighbors current.
//
// databaseWritten runs under the Store mutex, so the announcement only marks a
// database pending and wakes one worker per projection; the worker acquires a
// View (which takes the Store mutex itself) with no lock held. A failed
// catch-up is never silent: it logs WARN with its cause and schedules a retry,
// and because the update is a diff against the projection's own fingerprints,
// any later write or current read lands every change it missed. A database
// nobody has read similarity from yet is not built on a write.

import (
	"context"
	"time"
)

const (
	similarityWriteSettle = 150 * time.Millisecond
	similarityWriteRetry  = 30 * time.Second
)

// similarityWrites is the worker's pending set. Its own mutex is never held
// together with the Store's or the projection's.
type similarityWrites struct {
	pending map[string]bool
	wake    chan struct{}
	retry   map[string]bool
	// failures counts consecutive failed catch-ups per database with the same
	// cause. gormlin:284: one WARN per outage, at the third consecutive failure;
	// every other attempt is INFO, and the first success after an outage logs
	// one INFO recovered line. warned marks an outage that already warned.
	failures  map[string]int
	lastCause map[string]string
	warned    map[string]bool
	started   bool
	ctx       context.Context
	cancel    context.CancelFunc
}

// notifySimilarityWritten is called from databaseWritten under the Store lock.
func (s *Store) notifySimilarityWritten(database string) {
	s.similarityMu.Lock()
	projections := make([]*SimilarityProjection, 0, len(s.similarityProjections))
	for p := range s.similarityProjections {
		projections = append(projections, p)
	}
	s.similarityMu.Unlock()
	for _, p := range projections {
		p.noteWritten(database)
	}
}

// similarityProjectionFor returns the projection most recently registered on
// this Store, the one composition wires, for graph and recall traversal.
func (s *Store) similarityProjectionFor() *SimilarityProjection {
	if s == nil {
		return nil
	}
	s.similarityMu.Lock()
	defer s.similarityMu.Unlock()
	if s.similarityClosed {
		return nil
	}
	return s.similarityPrimary
}

func (p *SimilarityProjection) noteWritten(database string) {
	if p == nil || p.store == nil {
		return
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	w := &p.writes
	if w.pending == nil {
		w.pending, w.retry, w.wake = map[string]bool{}, map[string]bool{}, make(chan struct{}, 1)
		w.failures, w.lastCause, w.warned = map[string]int{}, map[string]string{}, map[string]bool{}
	}
	w.pending[database] = true
	if !w.started {
		w.started = true
		w.ctx, w.cancel = context.WithCancel(context.Background())
		go p.writeLoop(w.ctx, w.wake)
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (p *SimilarityProjection) stopWrites() {
	p.writeMu.Lock()
	if p.writes.cancel != nil {
		p.writes.cancel()
	}
	p.writeMu.Unlock()
}

func (p *SimilarityProjection) writeLoop(ctx context.Context, wake <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
		// Let a burst of frames (a save, then its embedding) settle into one diff.
		select {
		case <-ctx.Done():
			return
		case <-time.After(similarityWriteSettle):
		}
		p.writeMu.Lock()
		pending := p.writes.pending
		p.writes.pending = map[string]bool{}
		p.writeMu.Unlock()
		for database := range pending {
			p.catchUpWritten(ctx, database)
		}
	}
}

// catchUpWritten brings one in-memory state to the database's current View.
func (p *SimilarityProjection) catchUpWritten(ctx context.Context, database string) {
	p.mu.Lock()
	b := p.built[database]
	maintained := b != nil && b.fingerprints != nil && !p.closed
	p.mu.Unlock()
	if !maintained {
		return
	}
	started := time.Now()
	view, err := p.store.AcquireView(ctx, database)
	if err == nil {
		err = p.rebuildHeld(ctx, view, true)
		view.Release()
	}
	if ctx.Err() != nil {
		return
	}
	if err == nil {
		p.writeMu.Lock()
		failed, cause := p.writes.failures[database], p.writes.lastCause[database]
		delete(p.writes.failures, database)
		delete(p.writes.lastCause, database)
		delete(p.writes.warned, database)
		p.writeMu.Unlock()
		if failed > 0 {
			p.diagnostic("info", "projection_incremental", database, Generation{Database: database}, started, "recovered", "",
				"failed_attempts", failed, "last_cause", cause, "effect", "pending neighbor update landed")
		}
		return
	}
	if similarityIsStale(err) {
		// Another write landed meanwhile; its own announcement queues the next diff.
		p.noteWritten(database)
		return
	}
	p.writeMu.Lock()
	if p.writes.lastCause[database] == err.Error() {
		p.writes.failures[database]++
	} else {
		p.writes.failures[database], p.writes.lastCause[database] = 1, err.Error()
	}
	attempts := p.writes.failures[database]
	level := "info"
	if attempts >= 3 && !p.writes.warned[database] {
		level, p.writes.warned[database] = "warn", true
	}
	p.writeMu.Unlock()
	p.diagnostic(level, "projection_incremental", database, Generation{Database: database}, started, "pending", err.Error(),
		"consecutive_failures", attempts,
		"effect", "neighbor update pending; retried, and landed by the next write or current read", "retry_in_ms", similarityWriteRetry.Milliseconds())
	p.writeMu.Lock()
	if !p.writes.retry[database] {
		p.writes.retry[database] = true
		time.AfterFunc(similarityWriteRetry, func() {
			p.writeMu.Lock()
			delete(p.writes.retry, database)
			p.writeMu.Unlock()
			if ctx.Err() == nil {
				p.noteWritten(database)
			}
		})
	}
	p.writeMu.Unlock()
}
