package workexecution

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// eventOutbox is a job-result outbox that counts every read the executor makes of it and lets the test report
// a queued result the way the jobs store does.
type eventOutbox struct {
	mu                      sync.Mutex
	queued, scans, recovers int
	unreadable              []int // returned by successive recoveries; 0 once exhausted
	fire                    func()
}

func (o *eventOutbox) PendingJobResults(context.Context, int) ([]seam.JobResultOutboxRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.scans++
	return nil, nil
}
func (o *eventOutbox) QueuedJobResults(context.Context, int) ([]seam.JobResultOutboxRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.queued++
	return nil, nil
}
func (o *eventOutbox) RecoverJobResults(context.Context) (int, int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.recovers++
	if len(o.unreadable) == 0 {
		return 0, 0, nil
	}
	n := o.unreadable[0]
	o.unreadable = o.unreadable[1:]
	return 0, n, nil
}
func (o *eventOutbox) ReadJobResult(context.Context, seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	return seam.JobResultOutboxRecord{}, errors.New("not used")
}
func (o *eventOutbox) RecordJobResultDelivery(context.Context, seam.OpaqueID, int64, seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	return seam.JobResultOutboxRecord{}, errors.New("not used")
}
func (o *eventOutbox) ObserveQueuedResults(fn func()) func() {
	o.mu.Lock()
	o.fire = fn
	o.mu.Unlock()
	return func() {}
}
func (o *eventOutbox) counts() (queued, scans, recovers int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.queued, o.scans, o.recovers
}

type eventPublisher struct{}

func (eventPublisher) PublishJobResult(context.Context, seam.OpaqueID, uint64) (seam.JobResultPublication, error) {
	return seam.JobResultPublication{}, errors.New("not used")
}

func newEventExecutor(t *testing.T, outbox *eventOutbox) (*Executor, *lockedBuffer) {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := conversation.NewStore(h, log)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	authority := message.New(message.Config{Store: s, Journal: s})
	t.Cleanup(authority.Close)
	e, err := New(context.Background(), Config{Store: s, Messages: authority, Logger: log, JobResults: outbox, JobPublisher: eventPublisher{},
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 1}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	waitFor(t, 5*time.Second, "the catch-up pass", func() bool { _, _, r := outbox.counts(); return r >= 1 && e.Passes() >= 1 })
	return e, out
}

func waitFor(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %v", what, limit)
		}
	}
}

func passLines(out *lockedBuffer, woken string) int {
	n := 0
	for _, line := range out.lines() {
		if strings.Contains(line, `msg="work executor pass"`) && strings.Contains(line, woken) {
			n++
		}
	}
	return n
}

// An idle executor does nothing: after its one catch-up pass, no pass runs and no job file is read while
// nothing changes, and no retry is armed. A queued job result wakes exactly one pass, which reads the queue
// without scanning the retained job files.
func TestExecutorIsIdleUntilAJobResultIsQueued(t *testing.T) {
	outbox := &eventOutbox{}
	e, out := newEventExecutor(t, outbox)
	time.Sleep(50 * time.Millisecond) // let the catch-up pass finish its last step
	passes := e.Passes()
	queued, scans, recovers := outbox.counts()
	if at := e.nextDue(); !at.IsZero() {
		t.Fatalf("an idle executor armed a timer for %v", time.Until(at))
	}
	time.Sleep(400 * time.Millisecond)
	if got := e.Passes(); got != passes {
		t.Fatalf("an idle executor ran %d passes with nothing changed", got-passes)
	}
	if q, s, r := outbox.counts(); q != queued || s != scans || r != recovers {
		t.Fatalf("an idle executor read job results: queued %d->%d, scans %d->%d, recoveries %d->%d", queued, q, scans, s, recovers, r)
	}
	outbox.mu.Lock()
	fire := outbox.fire
	outbox.mu.Unlock()
	start := time.Now()
	fire()
	waitFor(t, time.Second, "a pass for the queued job result", func() bool { q, _, _ := outbox.counts(); return q == queued+1 })
	t.Logf("queued result delivered by a pass %v after it was reported", time.Since(start).Round(time.Millisecond))
	if _, s, r := outbox.counts(); s != scans || r != recovers {
		t.Fatalf("a queued result scanned the retained job files: scans %d->%d, recoveries %d->%d", scans, s, recovers, r)
	}
	if got := passLines(out, "job_result_queued"); got != 1 {
		t.Fatalf("%d passes logged job_result_queued as their cause, want 1", got)
	}
	for _, line := range out.lines() {
		if strings.Contains(line, "level=ERROR") || strings.Contains(line, "level=WARN") {
			t.Errorf("an idle executor logged a failure: %s", line)
		}
		if strings.Contains(line, `msg="work executor started"`) || strings.Contains(line, `msg="work executor pass"`) {
			t.Log(line)
		}
	}
}

// A held origin is retried when its backoff is due, with no other event, and the expired backoff does not
// fire again.
func TestHeldOriginIsRetriedWhenItsBackoffIsDue(t *testing.T) {
	e, out := newEventExecutor(t, &eventOutbox{})
	time.Sleep(50 * time.Millisecond)
	passes := e.Passes()
	e.mu.Lock()
	e.backoff["held-origin"] = retryState{until: time.Now().Add(250 * time.Millisecond), delay: 2 * time.Second}
	e.mu.Unlock()
	e.owe(owed{}, "rearm", false) // a hold is set inside a pass; this re-arms the loop's timer the same way, with no pass
	// Wait on the pass's log line, not on Passes(): the loop counts a pass before it logs it
	// (executor_wake.go), so a wait on the count can end in the gap between the two and read the log
	// before the line is written.
	waitFor(t, 2*time.Second, "the retry of the held origin", func() bool { return passLines(out, "retry_due:enrolled_work") >= 1 })
	if got := e.Passes(); got != passes+1 {
		t.Fatalf("the retry of the held origin ran %d passes, want 1", got-passes)
	}
	if got := passLines(out, "retry_due:enrolled_work"); got != 1 {
		t.Fatalf("%d passes logged retry_due:enrolled_work, want 1", got)
	}
	time.Sleep(400 * time.Millisecond)
	if got := e.Passes(); got != passes+1 {
		t.Fatalf("an expired backoff fired %d more passes", got-passes-1)
	}
}

// A job result whose parent could not be read is retried at its backoff with no other event; once nothing is
// unreadable the retry is disarmed.
func TestUnreadableJobParentIsRetriedAtItsBackoff(t *testing.T) {
	outbox := &eventOutbox{unreadable: []int{1}}
	e, out := newEventExecutor(t, outbox)
	start := time.Now()
	waitFor(t, 4*time.Second, "the job recovery retry", func() bool { _, _, r := outbox.counts(); return r == 2 })
	if waited := time.Since(start); waited < time.Second {
		t.Fatalf("the recovery retry ran after %v; it is armed for two seconds", waited)
	}
	if got := passLines(out, "retry_due:job_recovery"); got != 1 {
		t.Fatalf("%d passes logged retry_due:job_recovery, want 1", got)
	}
	time.Sleep(50 * time.Millisecond)
	if at := e.nextDue(); !at.IsZero() {
		t.Fatalf("the recovery retry stayed armed after a clean recovery: due in %v", time.Until(at))
	}
}
