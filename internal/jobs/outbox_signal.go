package jobs

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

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
	// retry is set by boot's deferred recovery when a parent read failed for a transient reason: the next
	// delivery read asks the executor for a recovery retry (QueuedJobResultsForDelivery).
	retry atomic.Bool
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
	rows, _, readErr, err := s.queuedJobResults(ctx, limit)
	return rows, errors.Join(err, readErr)
}

// QueuedJobResultsForDelivery returns a partial page even while a retained
// result is unreadable. retry requests another recovery pass: for that row, or
// for a result whose parent boot's deferred recovery could not read.
func (s *Store) QueuedJobResultsForDelivery(ctx context.Context, limit int) ([]seam.JobResultOutboxRecord, bool, error) {
	rows, retry, _, err := s.queuedJobResults(ctx, limit)
	return rows, s.queued.retry.Swap(false) || retry, err
}

func (s *Store) queuedJobResults(ctx context.Context, limit int) ([]seam.JobResultOutboxRecord, bool, error, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, false, nil, jobErr(seam.CodeJobInvalid, "job result limit is outside the bounded range")
	}
	if s.queued.overflow.Load() {
		if _, _, full, err := s.refillOutboxBounded(ctx, 0); err != nil {
			return nil, false, nil, err
		} else if !full {
			s.queued.overflow.Store(false)
		}
	}
	rows, retry, readErr := s.queuedRows(limit)
	return rows, retry, readErr, nil
}

// queuedRows is queuedRowsLocked under mu, with one DEBUG line (written after mu is released) naming the
// outbox sequences the rows were ordered by.
func (s *Store) queuedRows(limit int) ([]seam.JobResultOutboxRecord, bool, error) {
	s.mu.Lock()
	rows, retry, freed, readErr, notices := s.queuedRowsLocked(limit)
	var first, last uint64
	if len(rows) > 0 {
		first, last = s.outboxOrder.seq[rows[0].ResultID], s.outboxOrder.seq[rows[len(rows)-1].ResultID]
	}
	queued := len(s.outbox)
	s.mu.Unlock()
	flushMutationNotices(notices)
	if freed && s.queued.overflow.Load() {
		s.resultQueued() // removing the stale projection freed a slot for another job
	}
	if len(rows) > 0 {
		s.log.Debug("job result outbox read in queue order", "module", "jobs", "rows", len(rows), "queued", queued,
			"first_sequence", first, "last_sequence", last, "first_result_id", rows[0].ResultID)
	}
	return rows, retry, readErr
}

// outboxOrder numbers results in the order they entered the in-process outbox, so the deliverer hands a
// parent its child results in the order they were queued. A row's UpdatedAt is a wall clock (and, for a row
// rebuilt from its job file, the job's own time): it is for display, never for order.
type outboxOrder struct {
	next  uint64
	seq   map[seam.OpaqueID]uint64
	reads map[seam.OpaqueID]outboxReadStreak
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
func (s *Store) queuedRowsLocked(limit int) (pending []seam.JobResultOutboxRecord, retry, freed bool, readErr error, notices []func()) {
	readAt := now()
	if s.outboxOrder.reads == nil {
		s.outboxOrder.reads = make(map[seam.OpaqueID]outboxReadStreak)
	}
	for id := range s.outboxOrder.reads {
		if _, queued := s.outbox[id]; !queued {
			delete(s.outboxOrder.reads, id)
		}
	}
	for id := range s.outboxOrder.seq {
		if _, queued := s.outbox[id]; !queued {
			delete(s.outboxOrder.seq, id) // left the outbox (delivered, held, archived)
		}
	}
	for id, r := range s.outbox {
		target := r.Result.Source
		_, current, err := s.retainedOutboxRow(*r)
		if errors.Is(err, errStaleOutboxRow) {
			// Only the in-process projection is stale. Don't edit the retained
			// result, receipt, or delivery state using disproven evidence. The
			// Jobs view still reads the original; recovery reconciles the
			// authoritative retained result under the usual transcript checks.
			delete(s.outbox, id)
			delete(s.outboxOrder.seq, id)
			delete(s.outboxOrder.reads, id)
			if s.outboxByJob[target] == id {
				delete(s.outboxByJob, target)
			}
			freed, retry = true, true
			notices = append(notices, func() {
				s.log.Error("stale job result outbox row isolated", "job_id", target.JobID,
					"job_attempt_id", target.JobAttemptID, "result_id", id, "cause", err.Error(),
					"effect", "stale queue row removed; retained job evidence unchanged")
			})
			continue
		}
		if err != nil {
			retry = true
			if readErr == nil {
				readErr = err
			}
			level, failures := s.noteUnreadableOutboxRowLocked(id, readAt)
			notices = append(notices, func() {
				s.log.Log(context.Background(), level, "job result outbox row unreadable", "job_id", target.JobID,
					"job_attempt_id", target.JobAttemptID, "result_id", id, "cause", err.Error(), "failures", failures,
					"effect", "this row waits for retry; other job results remain deliverable")
			})
			continue
		}
		if streak, ok := s.outboxOrder.reads[id]; ok {
			delete(s.outboxOrder.reads, id)
			notices = append(notices, func() {
				s.log.Info("job result outbox row recovered", "job_id", target.JobID, "result_id", id, "failures", streak.failures)
			})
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
	return pending, retry, freed, readErr, notices
}

type outboxReadStreak struct {
	since    time.Time
	failures int
	warned   bool
}

// A read error is not proof that the retained result was replaced. Track a
// row's consecutive failures, regardless of error text, without retiring it.
func (s *Store) noteUnreadableOutboxRowLocked(id seam.OpaqueID, at time.Time) (slog.Level, int) {
	streak := s.outboxOrder.reads[id]
	if streak.failures == 0 {
		streak.since = at
	}
	streak.failures++
	level := slog.LevelInfo
	if !streak.warned && (streak.failures >= 3 || at.Sub(streak.since) >= 30*time.Second) {
		streak.warned = true
		level = slog.LevelWarn
	}
	s.outboxOrder.reads[id] = streak
	return level, streak.failures
}

// RecoverJobResults examines every retained command job once and queues each result its parent's transcript
// does not hold: the catch-up at boot, the delivery after an unarchive, and the retry. unreadable counts what time
// may change: parent transcripts and final-hold parent statuses that failed to read. Only that, or a held
// delivery, arms the executor's retry. A final hold whose parent is active and a result waiting on an archived
// chat arm nothing (the operator settles the first in Jobs, an unarchive the second), so idle reads no job.
func (s *Store) RecoverJobResults(ctx context.Context) (queued, unreadable int, err error) {
	if _, err = s.SettleEndedHeldJobResults(ctx); err != nil {
		return 0, 0, err
	}
	var st refillStats
	queued, unreadable, full, err := s.refillOutboxCounted(ctx, 0, &st)
	if err != nil {
		return queued, unreadable, err
	}
	if full {
		s.queued.overflow.Store(true) // the queue filled first: a freed slot resumes the scan (queuedJobResults)
	}
	if reader, _ := s.resolutionDependencies(); reader != nil {
		for _, parent := range st.finalParents {
			if _, readErr := reader.ReadJobResultParentStatus(ctx, parent); readErr != nil {
				if ctx.Err() != nil {
					return queued, unreadable, ctx.Err()
				}
				unreadable++ // settling it when its parent ends needs this read; retried at backoff
				s.log.Debug("held job result parent status unreadable", "module", "jobs", "parent_conversation_id", parent.Conversation.ConversationID,
					"parent_operation_id", parent.OperationID, "cause", jobResultStatusCause(readErr), "effect", "retried at backoff")
			}
		}
	}
	if unreadable > 0 {
		return queued, unreadable, nil
	}
	// The executor logs the idle INFO once delivery leaves nothing armed (workexecution/job_results.go).
	s.log.Debug("job result recovery owes no read retry", "module", "jobs", "final_held", len(st.finalParents), "archived_parent_waiting", st.archived,
		"queued", queued, "retained", st.retained, "effect", "final holds wait for the operator in Jobs; archived-parent results are delivered when their chat comes back")
	return queued, 0, nil
}

// parentGone reports whether a parent read failed because the conversation no longer exists in the active
// folder; such a result waits for the conversation to come back instead of being retried on a timer.
func parentGone(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}
