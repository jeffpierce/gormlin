package workexecution

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

type restartEntry struct {
	candidate conversation.ChildRestartCandidate
	retry     retryState
	attempts  int
	held      int
	warned    map[string]struct{}
	// seen is the retained-history version an attempt that was held started
	// from. Until it moves, the same history would give the same answer.
	seen string
}

// All fields are owned by the restart settler goroutine. Entries are
// process-local references to existing jobs, not enrollments: this queue
// cannot resume a child's execution.
type restartBacklog struct {
	loaded    bool
	entries   []restartEntry
	initRetry retryState
}

func nextRestartRetry(old retryState) retryState {
	delay := old.delay * 2
	if delay <= 0 {
		delay = 2 * time.Second
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	return retryState{delay: delay, until: time.Now().Add(delay)}
}

// settleRestartedChildren settles the children that were running when the
// previous process stopped, on its own goroutine for the life of the backlog.
// Classifying one reads the whole retained transcript history, which takes
// seconds on a large profile, so it never runs on the reconcile loop. A
// restart candidate is a child of the previous process, never an origin this
// process enrolled, so the loop never reconciles the same origin; where the
// two paths meet, the capture and publication owners deliver a result at most
// once.
//
// Between passes it waits for the earliest entry backoff still running, or for
// the retained history to move (an entry held on its history is tried again
// only once that history differs), and for nothing else: a backlog whose held
// entries wait on an unchanged history arms no timer.
func (e *Executor) settleRestartedChildren() {
	defer close(e.restartDone)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		wait, finished := e.restartPass(e.ctx)
		if finished || e.ctx.Err() != nil {
			return
		}
		var due <-chan time.Time
		if wait > 0 {
			timer.Reset(wait)
			due = timer.C
		}
		select {
		case <-e.ctx.Done():
			return
		case <-due:
		case <-e.historyWake:
		}
		timer.Stop()
	}
}

// restartPass makes one attempt at every due entry. It returns how long to wait
// for the next entry backoff (zero: no backoff is running, so only a history
// change wakes the settler) and whether the backlog is finished.
func (e *Executor) restartPass(ctx context.Context) (time.Duration, bool) {
	b := &e.restart
	if wait := time.Until(b.initRetry.until); wait > 0 {
		return wait, false
	}
	if !b.loaded {
		start := time.Now()
		scan, err := e.store.ScanRestartChildren(ctx)
		if err != nil {
			b.initRetry = nextRestartRetry(b.initRetry)
			e.notes.Fail(e.log, slog.LevelError, "restart_scan", boundedError(err), "restarted child scan held", "cause", boundedError(err), "effect", "boot-only scan retried with bounded backoff")
			return b.initRetry.delay, false
		}
		for _, c := range scan.Candidates {
			b.entries = append(b.entries, restartEntry{candidate: c})
		}
		b.loaded, b.initRetry = true, retryState{}
		e.notes.Recover(e.log, "restart_scan", "restarted child scan recovered")
		settled, left := countTotal(scan.Settled), countTotal(scan.Leftover)
		e.log.Info("restart result backlog captured", "receipt", true, "examined", scan.Examined,
			"settled", settled, "settled_by", countText(scan.Settled), "leftover", left, "leftover_by", countText(scan.Leftover),
			"candidates", len(b.entries), "elapsed", time.Since(start).Round(time.Millisecond),
			"effect", "settled children are not read again; each leftover is classified against retained history")
	}
	settled, kept := 0, b.entries[:0]
	for i := range b.entries {
		entry := b.entries[i]
		if ctx.Err() == nil && b.initRetry.until.IsZero() && e.restartDue(&entry) {
			// The live configuration is read for each attempt, so a long pass
			// never delivers against a revision read minutes earlier.
			snapshot, err := e.readConfig(ctx)
			if err != nil {
				b.initRetry = nextRestartRetry(b.initRetry)
				e.notes.Fail(e.log, slog.LevelWarn, "restart_config", boundedError(err), "restart result configuration held", "cause", boundedError(err), "effect", "backlog retained; retried with bounded backoff")
			} else {
				e.notes.Recover(e.log, "restart_config", "restart result configuration recovered")
				if e.attemptRestart(ctx, &entry, snapshot.Revision, len(b.entries)-settled-1) {
					settled++
					continue
				}
			}
		}
		kept = append(kept, entry)
	}
	b.entries = kept
	if len(b.entries) == 0 {
		return 0, true
	}
	if !b.initRetry.until.IsZero() {
		wait := time.Until(b.initRetry.until)
		b.initRetry.until = time.Time{}
		return max(wait, e.interval), false
	}
	b.initRetry = retryState{}
	// An entry whose backoff has passed was attempted above, or is held on an
	// unchanged history, which wakes the settler when it moves.
	var wait time.Duration
	for _, entry := range b.entries {
		if until := time.Until(entry.retry.until); until > 0 && (wait == 0 || until < wait) {
			wait = until
		}
	}
	if wait == 0 {
		return 0, false
	}
	return max(wait, e.interval), false
}

// restartDue reports whether an entry may be attempted now: its backoff has
// passed and, if it was held, the retained history has changed since.
func (e *Executor) restartDue(entry *restartEntry) bool {
	if time.Now().Before(entry.retry.until) {
		return false
	}
	return entry.seen == "" || e.store.RetainedHistoryVersion() != entry.seen
}
