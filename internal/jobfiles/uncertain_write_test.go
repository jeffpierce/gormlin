package jobfiles

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// lockedBuffer collects log output written from the failure goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// failingStore is a store whose writes of the ids in failIDs fail after the
// file was replaced (the sharing-violation-on-sync case). failIDs may be
// changed under the returned mutex.
func failingStore(t *testing.T) (*Store, *lockedBuffer, map[string]bool, *sync.Mutex) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	store := New(files, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close jobs store: %v", err)
		}
	})
	fail := map[string]bool{}
	var mu sync.Mutex
	write := store.files.WriteJSON
	store.writeJSON = func(name string, v any) error {
		if err := write(name, v); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		for id := range fail {
			if strings.HasSuffix(name, "/"+id+".json") {
				return errors.New("synthetic sharing violation after replace")
			}
		}
		return nil
	}
	return store, logs, fail, &mu
}

func waitForLog(t *testing.T, logs *lockedBuffer, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if out := logs.String(); strings.Contains(out, want) {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("log never contained %q:\n%s", want, logs.String())
	return ""
}

// One failed write of one job must leave everything usable: the call returns
// the writer's error, one WARN names the cause, and the same job and every
// other job read, write, list and scan at once.
func TestFailedWriteLogsOnceAndLeavesNothingRefused(t *testing.T) {
	ctx := context.Background()
	s, logs, fail, failMu := failingStore(t)
	for _, id := range []string{"one", "other"} {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateRunning}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.List(""); err != nil { // build the index
		t.Fatal(err)
	}
	failMu.Lock()
	fail["one"] = true
	failMu.Unlock()
	err := s.Write(Job{ID: "one", Kind: "dag", State: StateFailed, Cause: "exact"})
	if err == nil || !strings.Contains(err.Error(), "synthetic sharing violation") {
		t.Fatalf("the writer's own error was not returned: %v", err)
	}
	out := waitForLog(t, logs, "job file write failed")
	if n := strings.Count(out, "job file write failed"); n != 1 {
		t.Fatalf("want one WARN, got %d:\n%s", n, out)
	}
	for _, want := range []string{"level=WARN", "job_id=one", "kind=dag", "stage=replace", "cause=", "synthetic sharing violation", "effect="} {
		if !strings.Contains(out, want) {
			t.Fatalf("WARN lacks %q:\n%s", want, out)
		}
	}
	failMu.Lock()
	delete(fail, "one")
	failMu.Unlock()
	if _, err := s.Read("one"); err != nil {
		t.Fatalf("read of the failed job: %v", err)
	}
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone, Cause: "next"}); err != nil {
		t.Fatalf("next write of the failed job: %v", err)
	}
	if got, err := s.Read("one"); err != nil || got.Cause != "next" {
		t.Fatalf("next write not on disk: %+v %v", got, err)
	}
	if err := s.Write(Job{ID: "other", Kind: "dag", State: StateDone}); err != nil {
		t.Fatalf("other job: %v", err)
	}
	if _, err := s.List("dag"); err != nil {
		t.Fatalf("store-wide list: %v", err)
	}
	if _, err := s.ListRetainedStrict(""); err != nil {
		t.Fatalf("store-wide retained list: %v", err)
	}
	if _, err := s.ScanRetained(ctx, func(RetainedEntry) error { return nil }); err != nil {
		t.Fatalf("store-wide scan: %v", err)
	}
	if _, err := s.BeginFinalization("one"); err != nil {
		t.Fatalf("fresh pin on the failed job: %v", err)
	}
	if err := s.WriteSidecar("one", ReviewExt, map[string]string{"x": "y"}); err != nil {
		t.Fatalf("sidecar of the failed job: %v", err)
	}
	if err := s.Archive("one"); err != nil {
		t.Fatalf("archive of the failed job: %v", err)
	}
}

// The list keeps its last content, then the one failed file is re-read: the
// failed write landed (file replaced, then the error), so the list shows it.
func TestFailedWriteReReadsOnlyThatFileAndKeepsTheIndex(t *testing.T) {
	s, logs, fail, failMu := failingStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(""); err != nil {
		t.Fatal(err)
	}
	failMu.Lock()
	fail["one"] = true
	failMu.Unlock()
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateFailed, Cause: "landed"}); err == nil {
		t.Fatal("injected failure did not surface")
	}
	s.mu.Lock()
	indexKept := s.active != nil
	s.mu.Unlock()
	if !indexKept {
		t.Fatal("a failed write dropped the whole index")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		got := s.active["one"]
		pending := len(s.rereads)
		s.mu.Unlock()
		if pending == 0 && got.Cause == "landed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("one-file re-read never refreshed the index: %+v pending=%d", got, pending)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if strings.Contains(logs.String(), "jobs index built") && strings.Count(logs.String(), "jobs index built") > 1 {
		t.Fatalf("a failed write caused a second full index build:\n%s", logs.String())
	}
}

// An identical rewrite of a job is skipped when the index already holds it, but
// not while a failed write of that job is still being re-read: the file may
// then differ from the index, so the next write always goes to disk.
func TestRewriteWhileReReadPendingIsNotSkippedAsUnchanged(t *testing.T) {
	s := newFinalizationStore(t)
	writes := 0
	write := s.files.WriteJSON
	s.writeJSON = func(name string, v any) error { writes++; return write(name, v) }
	job := Job{ID: "one", Kind: "dag", State: StateRunning, Cause: "same", CreatedAt: time.Now().UTC()}
	if err := s.Write(job); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(""); err != nil {
		t.Fatal(err)
	}
	base := writes
	if err := s.Write(job); err != nil || writes != base {
		t.Fatalf("unchanged rewrite reached the file: writes=%d base=%d err=%v", writes, base, err)
	}
	s.mu.Lock()
	s.rereads = map[string]uint64{"one": 1}
	s.mu.Unlock()
	if err := s.Write(job); err != nil || writes != base+1 {
		t.Fatalf("rewrite during a pending re-read was skipped: writes=%d base=%d err=%v", writes, base, err)
	}
	s.mu.Lock()
	pending := len(s.rereads)
	s.mu.Unlock()
	if pending != 0 {
		t.Fatalf("a committed write did not settle the pending re-read: %d", pending)
	}
}
func TestPanickingWriteLeavesNothingRefused(t *testing.T) {
	s := newFinalizationStore(t)
	write := s.files.WriteJSON
	panics := true
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		if panics {
			panic("synthetic after-write panic")
		}
		return nil
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("write did not panic")
			}
		}()
		_ = s.Write(Job{ID: "panic", Kind: "dag", State: StateDone})
	}()
	panics = false
	if err := s.Write(Job{ID: "panic", Kind: "dag", State: StateDone, Cause: "again"}); err != nil {
		t.Fatalf("write after a panicked write: %v", err)
	}
	if _, err := s.List(""); err != nil {
		t.Fatal(err)
	}
}

func TestClaimFunctionsFindNothingToResolve(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if claim, _, _, err := s.ClaimUncertainWrite("one"); !errors.Is(err, ErrNoUncertainWrite) || claim != nil {
		t.Fatalf("claim: %v", err)
	}
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, "one", pin); !errors.Is(err, ErrNoUncertainWrite) || claim != nil {
		t.Fatalf("pin claim: %v", err)
	}
	if had, err := s.ForgetUncertainWrite(ctx, "one"); err != nil || had {
		t.Fatalf("forget: %v %v", had, err)
	}
}
