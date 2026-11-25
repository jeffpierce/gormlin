package conversation

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// rosterAnswerBudget is how long a caller waits for a page read. The UI gives up on a reply after ten seconds
	// (workerRosterClient.ts), and right after start the first read takes longer than that (it loads every child
	// assignment, then checks the retained jobs while the archived-jobs warm-up is using the same job files), so
	// the Board showed "Child agents failed" at every boot. A read that is not done by then is answered "loading".
	rosterAnswerBudget = 3 * time.Second
	// rosterReadCeiling bounds a read that keeps running after its caller was answered.
	rosterReadCeiling = 5 * time.Minute
	// rosterSettledFor is how long the result of a read that outlasted the budget answers new reads of the same
	// page, so a push that follows it does not start the same slow read again.
	rosterSettledFor  = 20 * time.Second
	rosterLastCap     = 32
	rosterLoadingNote = "Child agents are still loading after startup. They will appear here by themselves."
)

type rosterFlight struct {
	started time.Time
	done    chan struct{}
	page    seam.WorkerRosterPage
	err     error
	told    int // callers answered "loading" while this read ran; guarded by rosterFlights.mu
}

type rosterLast struct {
	page    seam.WorkerRosterPage
	err     error // the read failed; page is what the read before it returned
	at      time.Time
	settled bool // the read outlasted the budget: it answers reads for rosterSettledFor
}

// rosterFlights is the page reads in progress and the last page read per request, each keyed by principal,
// parent conversation, cursor and page size.
type rosterFlights struct {
	mu     sync.Mutex
	active map[string]*rosterFlight
	last   map[string]rosterLast
	walks  rosterWalks // worker_roster_walk.go: one inventory per walk over every page
}

// ReadWorkerRoster reads one page of the principal's workers. The read runs on its own context so that a caller
// that is answered "loading" (page.Loading, rows from the last read of that page if there is one) does not cancel
// it; when it finishes, the jobs topic is pushed and the Board reads again. A read that fails is returned to the
// callers still waiting for it, and the push makes the rest read again and see the same cause.
func (s *Store) ReadWorkerRoster(ctx context.Context, principal, parentConversationID seam.OpaqueID, rawCursor string, limit int) (seam.WorkerRosterPage, error) {
	if s == nil {
		return s.readWorkerRosterLogged(ctx, principal, parentConversationID, rawCursor, limit)
	}
	key := string(principal) + "\x00" + string(parentConversationID) + "\x00" + rawCursor + "\x00" + strconv.Itoa(limit)
	arrived := time.Now()
	f, settled := s.rosterFlights.join(key, arrived, func(f *rosterFlight) {
		go s.runRosterFlight(ctx, key, f, principal, parentConversationID, rawCursor, limit)
	})
	if settled != nil {
		s.log.Debug("conversation: worker roster answered from a read that finished moments ago", "module", string(seam.ModuleConversation),
			"principal_id", principal, "cursor_present", rawCursor != "", "age_ms", time.Since(settled.at).Milliseconds(), "rows", len(settled.page.Rows), "failed", settled.err != nil)
		return settled.page, settled.err
	}
	timer := time.NewTimer(max(rosterAnswerBudget-time.Since(f.started), 0))
	defer timer.Stop()
	select {
	case <-f.done:
		return f.page, f.err
	case <-ctx.Done():
		return seam.WorkerRosterPage{}, ctx.Err()
	case <-timer.C:
	}
	page, stale, err, finished := s.rosterFlights.answerLoading(key, f)
	if finished { // it ended between the timer and now: answer with its result; finish pushed nothing for this caller
		return page, err
	}
	s.log.Info("conversation: worker roster still loading", "module", string(seam.ModuleConversation), "principal_id", principal,
		"parent_conversation_id", parentConversationID, "cursor_present", rawCursor != "", "wait_ms", time.Since(arrived).Milliseconds(),
		"read_running_ms", time.Since(f.started).Milliseconds(), "rows_from_earlier_read", len(page.Rows), "had_earlier_read", stale,
		"effect", "the Board is told the list is loading and keeps what it shows; the host pushes the jobs topic when the read finishes")
	return page, nil
}

func (s *Store) runRosterFlight(ctx context.Context, key string, f *rosterFlight, principal, parent seam.OpaqueID, cursor string, limit int) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), rosterReadCeiling)
	defer cancel()
	page, err := s.readWorkerRosterLogged(bg, principal, parent, cursor, limit)
	told := s.rosterFlights.finish(key, f, page, err)
	if told == 0 {
		return
	}
	level, outcome := slog.LevelInfo, "served"
	if err != nil {
		level, outcome = slog.LevelWarn, "failed"
	}
	attrs := []any{"module", string(seam.ModuleConversation), "outcome", outcome, "principal_id", principal, "parent_conversation_id", parent,
		"cursor_present", cursor != "", "read_ms", time.Since(f.started).Milliseconds(), "callers_told_loading", told, "rows", len(page.Rows),
		"effect", "jobs topic pushed; the Board reads this page again"}
	if err != nil {
		attrs = append(attrs, "cause", err.Error())
	}
	s.log.Log(context.Background(), level, "conversation: worker roster finished loading", attrs...)
	notifyState(seam.StateTopicJobs, seam.StateScopeGlobal, 0)
}

// join returns the read in progress for key, starting one (start runs once, outside the lock) if there is none. A
// read that finished recently after outlasting the budget is returned as settled instead, and is not started again.
func (r *rosterFlights) join(key string, now time.Time, start func(*rosterFlight)) (*rosterFlight, *rosterLast) {
	r.mu.Lock()
	if f := r.active[key]; f != nil {
		r.mu.Unlock()
		return f, nil
	}
	if last, ok := r.last[key]; ok && last.settled && now.Sub(last.at) < rosterSettledFor {
		r.mu.Unlock()
		return nil, &last
	}
	f := &rosterFlight{started: now, done: make(chan struct{})}
	if r.active == nil {
		r.active = map[string]*rosterFlight{}
	}
	r.active[key] = f
	r.mu.Unlock()
	start(f)
	return f, nil
}

// answerLoading is the page for a caller whose read outlasted the budget: the rows of the last read of this page,
// or none. It records that the caller was told, so finish pushes. If the read finished meanwhile it returns the
// read's own result with finished true, and records nothing.
func (r *rosterFlights) answerLoading(key string, f *rosterFlight) (page seam.WorkerRosterPage, had bool, err error, finished bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[key] != f {
		return f.page, false, f.err, true
	}
	f.told++
	page = seam.WorkerRosterPage{Rows: []seam.WorkerRosterRow{}, ObservedAt: time.Now().UTC()}
	if last, ok := r.last[key]; ok && last.page.Rows != nil {
		page, had = last.page, true
	}
	page.Available, page.Loading, page.LoadingNote = true, true, rosterLoadingNote
	return page, had, nil, false
}

// finish settles a read: its callers are released, and a page that was read successfully is remembered. It returns
// how many callers were answered "loading" while it ran.
func (r *rosterFlights) finish(key string, f *rosterFlight, page seam.WorkerRosterPage, err error) int {
	r.mu.Lock()
	f.page, f.err = page, err
	delete(r.active, key)
	if r.last == nil || len(r.last) >= rosterLastCap {
		r.last = map[string]rosterLast{}
	}
	settled := f.told > 0 || time.Since(f.started) >= rosterAnswerBudget
	if err == nil {
		r.last[key] = rosterLast{page: page, at: time.Now(), settled: settled}
	} else if settled { // a failing slow read is not repeated at once by the push that follows it
		r.last[key] = rosterLast{page: r.last[key].page, err: err, at: time.Now(), settled: true}
	}
	told := f.told
	r.mu.Unlock()
	close(f.done)
	return told
}
