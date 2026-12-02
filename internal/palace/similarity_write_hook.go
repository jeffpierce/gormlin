package palace

// similarity_write_hook.go — Gormlin-native. The Store announces every
// committed database write through databaseWritten (agents_changes.go); this
// file turns that announcement into a background catch-up of the in-memory
// similarity state, so a read right after a write finds neighbors current.
//
// databaseWritten runs under the Store mutex, so the announcement only marks a
// database pending and wakes one worker per projection; the worker acquires a
// View (which takes the Store mutex itself) with no lock held. A failed
// catch-up is never silent: it is counted once per outage (INFO per attempt,
// one WARN at the third same-cause failure; similarity_attempt_log.go) and a
// retry is scheduled, and because the update is a diff against the projection's own fingerprints,
// any later write or current read lands every change it missed. A database
// nobody has read similarity from yet is not built on a write.

import (
	"context"
	"time"
)

const similarityWriteSettle = 150 * time.Millisecond

// similarityWriteRetry is the delay before a failed catch-up is retried.
var similarityWriteRetry = 30 * time.Second

// similarityWrites is the worker's pending set. Its own mutex is never held
// together with the Store's or the projection's.
type similarityWrites struct {
	pending map[string]bool
	wake    chan struct{}
	retry   map[string]*time.Timer
	stopped bool
	// failures counts consecutive failed catch-ups per database: failures with
	// no success in between, whatever the cause text (jeff:167, 17:29 PT).
	// gormlin:284: one WARN per outage, at the third consecutive failure; every
	// other attempt is INFO, and the first success after an outage logs one
	// INFO recovered line. causes lists the streak's distinct causes; warned
	// marks an outage that already warned.
	failures  map[string]int
	lastCause map[string]string
	causes    map[string][]string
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
	if w.stopped {
		return
	}
	w.initLocked()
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
	p.writes.stopped = true
	if p.writes.cancel != nil {
		p.writes.cancel()
	}
	for database, timer := range p.writes.retry {
		timer.Stop()
		delete(p.writes.retry, database)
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
// While a background build of that database runs it does nothing: the build
// publishes at its own generation and then asks for this catch-up itself.
func (p *SimilarityProjection) catchUpWritten(ctx context.Context, database string) {
	p.mu.Lock()
	b := p.built[database]
	maintained := b != nil && b.corpus != nil && !p.closed && p.jobs[database] == nil
	p.mu.Unlock()
	if !maintained {
		return
	}
	// rebuildHeld reports its own outcome (attemptSettled); only a View that
	// cannot be acquired is counted here.
	started := time.Now()
	view, err := p.store.AcquireView(ctx, database)
	if err != nil {
		if ctx.Err() == nil {
			p.catchUpFailed(database, "projection_incremental", "acquire_view", started, err)
		}
		return
	}
	err = p.rebuildHeld(ctx, view, true)
	view.Release()
	if cause, ok := similarityNeedsBuild(err); ok {
		// A bulk change or a widened policy: build off this path; reads keep
		// answering from the earlier state, marked rebuilding.
		p.startJob(database, cause)
		return
	}
	if ctx.Err() == nil && similarityIsStale(err) {
		// Another write landed meanwhile; queue the next diff (DEBUG, not WARN).
		p.noteWritten(database)
	}
}
