package conversation

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// openClosableHomes opens homes the test closes itself; a cleanup closes them
// only if the test did not get that far.
func openClosableHomes(t *testing.T) *homes.Homes {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

// A retry of a failed child record writes through the data root's homes, so
// it ends with them: closing the homes stops the retry, which gets one last
// attempt before the close returns, and nothing writes after. A retry still
// running when the homes close held the jobs store open ("still has active
// operations"), or wrote to a closed store, and the result was lost without
// a word.
func TestChildRecordRetryEndsWhenTheHomesClose(t *testing.T) {
	old := childResultPersistDelays
	childResultPersistDelays = []time.Duration{0, time.Hour}
	t.Cleanup(func() { childResultPersistDelays = old })
	h := openClosableHomes(t)
	logs := &recordedLog{}
	s := NewStore(h, slog.New(logs))

	var mu sync.Mutex
	attempts, afterClose, closed := 0, 0, false
	first := make(chan struct{})
	s.recordLater("result", "result-close", "origin-close", func(context.Context) (bool, error) {
		mu.Lock()
		attempts++
		if attempts == 1 {
			close(first)
		}
		if closed {
			afterClose++
		}
		mu.Unlock()
		// The real write reads and replaces the job file through the jobs store.
		if _, _, err := h.Jobs.ReadRetained("origin-close"); err != nil {
			return false, err
		}
		return false, errors.New("the job file is still held")
	})
	<-first
	if err := h.Close(); err != nil {
		t.Fatalf("close the homes while a record retry waits: %v", err)
	}
	mu.Lock()
	closed = true
	got := attempts
	mu.Unlock()
	if got != 2 {
		t.Fatalf("attempts by the time the close returned = %d, want 2 (the first, and a last one when the homes closed)", got)
	}
	rec, ok := logs.find("conversation.child.result_record_abandoned")
	if !ok || rec["cause"] == "" || !strings.Contains(rec["effect"], "lost") {
		t.Fatalf("giving up at close was not an ERROR with its cause and effect: %v %v", rec, ok)
	}
	if _, ok := logs.find("conversation.child.result_recorded"); ok {
		t.Fatal("a failed record was logged as recorded")
	}
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if afterClose != 0 {
		t.Fatalf("%d record attempts ran after the homes closed", afterClose)
	}
}

// The last attempt at close can succeed; then the record is in the file and
// nothing is abandoned.
func TestChildRecordRetryLastAttemptAtCloseCanSucceed(t *testing.T) {
	old := childResultPersistDelays
	childResultPersistDelays = []time.Duration{0, time.Hour}
	t.Cleanup(func() { childResultPersistDelays = old })
	h := openClosableHomes(t)
	logs := &recordedLog{}
	s := NewStore(h, slog.New(logs))
	var mu sync.Mutex
	attempts := 0
	first := make(chan struct{})
	s.recordLater("quiet", "result-last", "origin-last", func(context.Context) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts == 1 {
			close(first)
			return false, errors.New("the job file is still held")
		}
		return true, nil
	})
	<-first
	if err := h.Close(); err != nil {
		t.Fatalf("close the homes while a record retry waits: %v", err)
	}
	if rec, ok := logs.find("conversation.child.quiet_recorded"); !ok || rec["attempt"] != "2" {
		t.Fatalf("the last attempt at close was not recorded: %v %v", rec, ok)
	}
	if _, ok := logs.find("conversation.child.quiet_record_abandoned"); ok {
		t.Fatal("a record that landed was logged as abandoned")
	}
}

// A failed write after the homes started closing gets no retry loop (nothing
// would be left to write to); it is an ERROR naming that, at once.
func TestChildRecordRetryAfterTheHomesClosedIsAbandonedOutLoud(t *testing.T) {
	old := childResultPersistDelays
	childResultPersistDelays = []time.Duration{0, time.Hour}
	t.Cleanup(func() { childResultPersistDelays = old })
	h := openClosableHomes(t)
	logs := &recordedLog{}
	s := NewStore(h, slog.New(logs))
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	attempts := 0
	s.recordLater("result", "result-late", "origin-late", func(context.Context) (bool, error) {
		mu.Lock()
		attempts++
		mu.Unlock()
		return false, errors.New("unreachable")
	})
	rec, ok := logs.find("conversation.child.result_record_abandoned")
	if !ok || !strings.Contains(rec["cause"], "closing") {
		t.Fatalf("a retry refused at close was not an ERROR naming the close: %v %v", rec, ok)
	}
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if attempts != 0 {
		t.Fatalf("%d attempts ran against closed homes", attempts)
	}
}
