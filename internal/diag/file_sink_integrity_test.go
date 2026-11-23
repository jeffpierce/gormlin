package diag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type failingDiagnosticHandler struct{}

func (failingDiagnosticHandler) Enabled(context.Context, slog.Level) bool { return true }
func (failingDiagnosticHandler) Handle(context.Context, slog.Record) error {
	return errors.New("synthetic record failure")
}
func (h failingDiagnosticHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h failingDiagnosticHandler) WithGroup(string) slog.Handler      { return h }

func TestFailedWriteCannotBecomeSuccessfulFlushAfterRecoveryOrSwap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	sink, err := NewFileSink(path, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	slot := NewFileSinkSlot(sink, "json", path)
	defer slot.Close()
	_ = sink.enqueue(failingDiagnosticHandler{}, slog.NewRecord(time.Now(), slog.LevelWarn, "fixture", 0))
	if err := slot.FlushBefore(context.Background(), time.Second); err == nil {
		t.Fatal("failed record reported written")
	}
	slog.New(slot.Handler()).Warn("later successful record")
	if err := slot.FlushBefore(context.Background(), time.Second); err == nil {
		t.Fatal("recovery erased prior record loss")
	}
	nextPath := filepath.Join(t.TempDir(), "next")
	next, err := NewFileSink(nextPath, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := slot.Swap(next, "json", nextPath); err == nil {
		t.Fatal("close erased failed predecessor evidence")
	}
	if err := slot.FlushBefore(context.Background(), time.Second); err == nil {
		t.Fatal("swap erased predecessor loss")
	}
}

func TestRetentionWaitDoesNotHoldProducerOrFlushLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	sink, err := NewFileSink(path, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	slot := NewFileSinkSlot(sink, "json", path)
	release := make(chan struct{})
	blocker := &blockingHandler{entered: make(chan struct{}), release: release}
	_ = sink.enqueue(blocker, slog.NewRecord(time.Now(), slog.LevelWarn, "fixture blocked IO", 0))
	<-blocker.entered
	defer func() { close(release); _ = slot.Close() }()
	changed := make(chan error, 1)
	go func() { changed <- slot.ChangeRetention("json", path, 1<<20, time.Hour) }()
	deadline := time.Now().Add(time.Second)
	for slot.updateMu.TryLock() {
		slot.updateMu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("retention mutation never started")
		}
		time.Sleep(time.Millisecond)
	}
	produced := make(chan struct{})
	go func() { slog.New(slot.Handler()).Warn("unrelated input"); close(produced) }()
	select {
	case <-produced:
	case <-time.After(time.Second):
		t.Fatal("retention blocked logging")
	}
	if err := slot.FlushBefore(context.Background(), 20*time.Millisecond); !errors.Is(err, ErrFlushTimeout) {
		t.Fatalf("stalled consumer flush=%v", err)
	}
	select {
	case err := <-changed:
		if err == nil {
			t.Fatal("stalled retention claimed success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("retention did not return its bounded uncertainty")
	}
}

func TestReopenAndAgeMaintenanceWithoutNewRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	// Exercise the same single-writer methods without starting a competing worker.
	sink := &FileSink{path: path, maxBytes: 1 << 20, budgetBytes: 1 << 20, maxAge: time.Hour}
	sink.setFormat("json")
	old := time.Now().Add(-2 * time.Hour)
	segment := sink.segmentPath(old.Add(-time.Minute).UnixNano(), old.UnixNano())
	if err := os.WriteFile(segment, []byte("synthetic retained segment"), 0600); err != nil {
		t.Fatal(err)
	}
	sink.maintain()
	if sink.file == nil {
		t.Fatal("maintenance did not reopen unavailable active file")
	}
	defer sink.file.Close()
	if _, err := os.Stat(segment); !os.IsNotExist(err) {
		t.Fatalf("expired segment remains: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "diag.log.reopened") || !strings.Contains(string(data), "diag.log.pruned") {
		t.Fatalf("maintenance lacks recovery/prune evidence: %s", data)
	}
}

func TestRecoveryRetainedWithoutDebugSelection(t *testing.T) {
	var output bytes.Buffer
	handler := New(slog.NewTextHandler(&output, nil))
	handler.SetLevel(slog.LevelInfo) // the recovery line is INFO; at the WARN default it does not print
	log := slog.New(handler).With("module", "heartbeat")
	tr := NewTransition(1)
	tr.Fail(log, slog.LevelWarn, "fixture", "disk", "failed")
	tr.Fail(log, slog.LevelWarn, "fixture", "disk", "repeat hidden")
	tr.Recover(log, "fixture", "recovered")
	if !strings.Contains(output.String(), "msg=recovered") || strings.Contains(output.String(), "repeat hidden") {
		t.Fatalf("default admission: %s", output.String())
	}
}

func TestObservationSeparatesRecoveredHealthFromEvidenceLoss(t *testing.T) {
	sink := &FileSink{budgetBytes: 1024, maxAge: time.Hour}
	sink.noteWriteError(errors.New("synthetic write failure"))
	slot := NewFileSinkSlot(sink, "json", "fixture")
	before := slot.Observe()
	if before.RuntimeError == "" || before.EvidenceLoss == "" {
		t.Fatal("failure missing from observation")
	}
	sink.setOperationError("write", nil)
	after := slot.Observe()
	if after.RuntimeError != "" || after.EvidenceLoss == "" {
		t.Fatalf("recovery conflated health with historical loss: %+v", after)
	}
}

func TestDerivedValueCanLogAndChangeFormatWithoutRecursiveSlotLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	sink, err := NewFileSink(path, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	slot := NewFileSinkSlot(sink, "json", path)
	defer slot.Close()
	log := slog.New(slot.Handler())
	var once sync.Once
	derived := log.With("fixture", LazyValue(func() string {
		once.Do(func() {
			if err := slot.ChangeFormat("text", path); err != nil {
				t.Error(err)
			}
			log.Warn("nested diagnostic")
		})
		return "synthetic"
	}))
	done := make(chan struct{})
	go func() { derived.Warn("outer diagnostic"); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("LogValuer ran under recursive slot lock")
	}
	if err := slot.FlushBefore(context.Background(), time.Second); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "msg=\"outer diagnostic\"") || strings.Contains(string(data), "\"msg\":\"outer diagnostic\"") {
		t.Fatalf("derived handler crossed a format publication with its stale encoder: %s", data)
	}
}
