package jobfiles

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

type reentrantJobLog struct{ store *Store }

func (h reentrantJobLog) Enabled(context.Context, slog.Level) bool { return true }
func (h reentrantJobLog) Handle(context.Context, slog.Record) error {
	_, err := h.store.List("")
	return err
}
func (h reentrantJobLog) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h reentrantJobLog) WithGroup(string) slog.Handler      { return h }

func TestDeferredWriteFailureKeepsIndexAndNotifiesAfterUnlock(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	t.Cleanup(func() { _ = store.Close() }) // its index is written in the background
	if err = store.Write(Job{ID: "one", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.List(""); err != nil {
		t.Fatal(err)
	}
	sink := &reentrantRetainedSink{store: store}
	store.SetStateChangeSink(sink)
	stamp := store.RetainedStamp()
	var notify func()
	write := store.files.WriteJSON
	store.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic post-write failure")
	}
	err = store.WriteDeferred(Job{ID: "one", Kind: "synthetic", State: StateDone}, &notify)
	if err == nil || notify == nil {
		t.Fatalf("uncertain write was not reported: %v", err)
	}
	store.mu.Lock()
	cached := store.active != nil
	store.mu.Unlock()
	if !cached || store.RetainedStamp() == stamp {
		t.Fatal("a failed write must keep the index and still move the stamp")
	}
	sink.mu.Lock()
	before := sink.calls
	sink.mu.Unlock()
	if before != 0 {
		t.Fatal("notification ran before owner released its lock")
	}
	if err = localJobFinish(t, func() error { notify(); return nil }); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.calls == 0 || sink.err != nil {
		t.Fatalf("notification reentry failed: %d %v", sink.calls, sink.err)
	}
}

func TestDeferredWriteIfAbsentOnlyNotifiesOnAttempt(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	job := Job{ID: "one", Kind: "synthetic", State: StateDone}
	var notify func()
	created, err := store.WriteIfAbsentDeferred(job, &notify)
	if err != nil || !created || notify == nil {
		t.Fatalf("create: %v %v", created, err)
	}
	notify()
	notify = nil
	created, err = store.WriteIfAbsentDeferred(job, &notify)
	if err != nil || created || notify != nil {
		t.Fatalf("duplicate create: %v %v", created, err)
	}
}

func TestDeferredWriteAndStampedCreateLogAfterUnlock(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	store.log = slog.New(reentrantJobLog{store: store})
	if err = localJobFinish(t, func() error { return store.Write(Job{ID: "one", Kind: "synthetic", State: StateDone}) }); err != nil {
		t.Fatal(err)
	}
	job := PrepareAbsentJob(Job{ID: "two", Kind: "synthetic", State: StateDone})
	if err = localJobFinish(t, func() error {
		_, _, err := store.CreateIfAbsent(context.Background(), job)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
