package jobfiles

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Same-file serialisation survives: a second write of a job waits for an
// earlier write of that job still inside its file I/O (pinned writers release
// the store mutex for it); other jobs are not delayed.
func TestWriteWaitsForEarlierWriteOfSameJobOnly(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.ReadRetained("target")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.BeginFinalization("target")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	next := before
	next.Title = "updated"
	next = PrepareActiveReplacement(next)
	entered, proceed := make(chan struct{}), make(chan struct{})
	write := s.files.WriteJSON
	var enteredOnce sync.Once
	s.writeJSON = func(path string, value any) error {
		first := false
		enteredOnce.Do(func() { first = true; close(entered) })
		if first {
			<-proceed
		}
		return write(path, value)
	}
	pinned := make(chan error, 1)
	go func() {
		var notify func()
		_, _, err := s.ReplaceActiveIfUnchangedPinned(ctx, before, next, pin, &notify)
		if notify != nil {
			notify()
		}
		pinned <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("pinned writer did not enter")
	}
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	if _, err := s.Read("target"); err != nil {
		t.Fatalf("read during the write: %v", err)
	}
	same := make(chan error, 1)
	go func() { same <- s.Write(Job{ID: "target", Kind: "dag", State: StateDone, Title: "later"}) }()
	select {
	case err := <-same:
		t.Fatalf("same-job write did not wait for the earlier write: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	s.mu.Lock() // the earlier write has released the store mutex; other jobs go on
	s.mu.Unlock()
	close(proceed)
	if err := <-pinned; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-same:
		if err != nil {
			t.Fatalf("same-job write after the earlier one ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("same-job write never ran")
	}
	if got, err := s.Read("target"); err != nil || got.Title != "later" {
		t.Fatalf("later write lost: %+v %v", got, err)
	}
}

// A pinned write that fails ends cleanly too: its pin closes at once and the
// job is writable again.
func TestPinnedWriteFailureLeavesNothingRefused(t *testing.T) {
	ctx := context.Background()
	s, logs, fail, failMu := failingStore(t)
	if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.ReadRetained("target")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.BeginFinalization("target")
	if err != nil {
		t.Fatal(err)
	}
	next := before
	next.Title = "written"
	next = PrepareActiveReplacement(next)
	failMu.Lock()
	fail["target"] = true
	failMu.Unlock()
	var notify func()
	matched, attempted, err := s.ReplaceActiveIfUnchangedPinned(ctx, before, next, pin, &notify)
	if notify != nil {
		notify()
	}
	if err == nil || matched || !attempted {
		t.Fatalf("attempt classification: %v %v %v", matched, attempted, err)
	}
	waitForLog(t, logs, "job file write failed")
	if err := pin.TryClose(); err != nil {
		t.Fatalf("pin of the failed write did not close: %v", err)
	}
	failMu.Lock()
	delete(fail, "target")
	failMu.Unlock()
	if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone, Title: "after"}); err != nil {
		t.Fatalf("write after the failed pinned write: %v", err)
	}
	if _, err := s.ScanRetained(ctx, func(RetainedEntry) error { return nil }); err != nil {
		t.Fatalf("scan: %v", err)
	}
}
