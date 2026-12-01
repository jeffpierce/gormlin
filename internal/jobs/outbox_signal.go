package jobs

import (
	"context"
	"errors"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resultObservers are told that a job result entered the in-process outbox, so the deliverer runs when there is
// a result to deliver instead of re-reading every job file on a clock.
type resultObservers struct {
	mu   sync.Mutex
	next int
	list atomic.Pointer[[]resultObserver]
	// overflow is set when a finished job's result found the bounded queue full: it is owed but only a scan of
	// the retained jobs can queue it, which the next queued read does once a slot is free.
	overflow atomic.Bool
}

type resultObserver struct {
	id int
	fn func()
}

// ObserveQueuedResults registers fn to be told, after the job store's locks are released, that a finished job's
// result was queued for its parent. fn must only record the change and return. The returned stop removes it.
func (s *Store) ObserveQueuedResults(fn func()) (stop func()) {
	if s == nil || fn == nil {
		return func() {}
	}
	o := &s.queued
	o.mu.Lock()
	o.next++
	id := o.next
	var current []resultObserver
	if p := o.list.Load(); p != nil {
		current = *p
	}
	next := append(append(make([]resultObserver, 0, len(current)+1), current...), resultObserver{id: id, fn: fn})
	o.list.Store(&next)
	o.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			var current []resultObserver
			if p := o.list.Load(); p != nil {
				current = *p
			}
			kept := make([]resultObserver, 0, len(current))
			for _, r := range current {
				if r.id != id {
					kept = append(kept, r)
				}
			}
			o.list.Store(&kept)
		})
	}
}

// resultQueued tells the observers; it is delivered as a mutation notice, after the store lock is released.
func (s *Store) resultQueued() {
	if p := s.queued.list.Load(); p != nil {
		for _, r := range *p {
			r.fn()
		}
	}
}

// QueuedJobResults is PendingJobResults without the recovery scan: the results already in the in-process
// outbox, oldest first. A newly finished job's result is put there when its file is written, so delivering it
// needs no read of the other job files.
func (s *Store) QueuedJobResults(ctx context.Context, limit int) ([]seam.JobResultOutboxRecord, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, jobErr(seam.CodeJobInvalid, "job result limit is outside the bounded range")
	}
	if s.queued.overflow.Load() {
		if _, _, full, err := s.refillOutboxBounded(ctx, 0); err != nil {
			return nil, err
		} else if !full {
			s.queued.overflow.Store(false)
		}
	}
	return s.queuedRows(limit)
}

// queuedRows is queuedRowsLocked under mu, with one DEBUG line (written after mu is released) naming the
// outbox sequences the rows were ordered by.
func (s *Store) queuedRows(limit int) ([]seam.JobResultOutboxRecord, error) {
	s.mu.Lock()
	rows, err := s.queuedRowsLocked(limit)
	var first, last uint64
	if len(rows) > 0 {
		first, last = s.outboxOrder.seq[rows[0].ResultID], s.outboxOrder.seq[rows[len(rows)-1].ResultID]
	}
	queued := len(s.outbox)
	s.mu.Unlock()
	if len(rows) > 0 {
		s.log.Debug("job result outbox read in queue order", "module", "jobs", "rows", len(rows), "queued", queued,
			"first_sequence", first, "last_sequence", last, "first_result_id", rows[0].ResultID)
	}
	return rows, err
}

// outboxOrder numbers results in the order they entered the in-process outbox, so the deliverer hands a
// parent its child results in the order they were queued. A row's UpdatedAt is a wall clock (and, for a row
// rebuilt from its job file, the job's own time): it is for display, never for order.
type outboxOrder struct {
	next uint64
	seq  map[seam.OpaqueID]uint64
}

// noteOutboxQueuedLocked gives a result that just entered s.outbox the next outbox sequence. The caller holds mu.
func (s *Store) noteOutboxQueuedLocked(id seam.OpaqueID) {
	o := &s.outboxOrder
	if o.seq == nil {
		o.seq = map[seam.OpaqueID]uint64{}
	}
	o.next++
	o.seq[id] = o.next
}

// queuedRowsLocked revalidates and returns the pending and held outbox rows in outbox sequence order. The
// caller holds mu.
func (s *Store) queuedRowsLocked(limit int) ([]seam.JobResultOutboxRecord, error) {
	for id := range s.outboxOrder.seq {
		if _, queued := s.outbox[id]; !queued {
			delete(s.outboxOrder.seq, id) // left the outbox (delivered, held, archived)
		}
	}
	pending := make([]seam.JobResultOutboxRecord, 0)
	for _, r := range s.outbox {
		_, current, err := s.retainedOutboxRow(*r)
		if err != nil {
			return nil, err
		}
		*r = current
		if current.State == seam.JobResultPending || current.State == seam.JobResultHeld {
			pending = append(pending, current)
		}
	}
	seq := s.outboxOrder.seq
	sort.Slice(pending, func(i, j int) bool {
		if a, b := seq[pending[i].ResultID], seq[pending[j].ResultID]; a != b {
			return a < b
		}
		return pending[i].ResultID < pending[j].ResultID
	})
	if len(pending) > limit {
		pending = pending[:limit]
	}
	return pending, nil
}

// RecoverJobResults examines every retained command job once and queues each result its parent's transcript
// does not hold. It is the catch-up for results owed across a restart (a result has no event while Gormlin is
// closed) and the retry of results that were held or whose parent could not be read. It reports how many it
// queued and how many parents could not be read for a reason other than no longer existing.
func (s *Store) RecoverJobResults(ctx context.Context) (queued, unreadable int, err error) {
	if _, err = s.SettleEndedHeldJobResults(ctx); err != nil {
		return 0, 0, err
	}
	queued, unreadable, _, err = s.refillOutboxBounded(ctx, 0)
	return queued, unreadable, err
}

// parentGone reports whether a parent read failed because the conversation no longer exists in the active
// folder; such a result waits for the conversation to come back instead of being retried on a timer.
func parentGone(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}
