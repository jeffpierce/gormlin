package jobfiles

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reentrantRetainedSink struct {
	store *Store
	mu    sync.Mutex
	calls int
	err   error
}

func (s *reentrantRetainedSink) Changed(_ seam.StateTopic, _ string, _ int64) {
	_, err := s.store.ListRetainedStrict("")
	s.mu.Lock()
	s.calls++
	if err != nil {
		s.err = err
	}
	s.mu.Unlock()
}
func localJobFinish(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("reentrant retained read blocked")
		return nil
	}
}
func TestLocalJobPlacementNotificationReentry(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	sink := &reentrantRetainedSink{store: s}
	s.SetStateChangeSink(sink)
	if err = localJobFinish(t, func() error {
		return s.Write(Job{ID: "job", Kind: "command", State: StateDone, Body: []byte(`{"record":{"job_id":"job","job_attempt_id":"attempt"}}`)})
	}); err != nil {
		t.Fatal(err)
	}
	if err = localJobFinish(t, func() error { return s.Archive("job") }); err != nil {
		t.Fatal(err)
	}
	if err = localJobFinish(t, func() error { return s.Unarchive("job") }); err != nil {
		t.Fatal(err)
	}
	if err = localJobFinish(t, func() error { return s.Delete("job", "local-test") }); err != nil {
		t.Fatal(err)
	}
	orphan, err := files.Path(KindFolder("command") + "/orphan" + ReviewExt)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(orphan), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(orphan, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = localJobFinish(t, func() error { return s.DeleteOrphanSidecars("orphan", "local-test") }); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	calls, readErr := sink.calls, sink.err
	sink.mu.Unlock()
	if calls < 10 || readErr != nil {
		t.Fatalf("calls=%d err=%v", calls, readErr)
	}
}
func TestLocalJobPartialPlacementStillNotifies(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err = s.Write(Job{ID: "partial", Kind: "command", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{KindFolder("command") + "/partial" + LogExt, KindFolder("command") + "/partial" + ReviewExt, KindArchiveFolder("command") + "/partial" + ReviewExt} {
		p, e := files.Path(rel)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(p, []byte("local"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	sink := &reentrantRetainedSink{store: s}
	s.SetStateChangeSink(sink)
	if err = localJobFinish(t, func() error { return s.Archive("partial") }); err == nil {
		t.Fatal("expected conflicting review sidecars")
	}
	moved, _ := files.Path(s.archivedHome("command", "partial") + "/partial" + LogExt)
	if _, err = os.Stat(moved); err != nil {
		t.Fatalf("earlier sidecar move not retained: %v", err)
	}
	sink.mu.Lock()
	calls, readErr := sink.calls, sink.err
	sink.mu.Unlock()
	if calls != 2 || readErr != nil {
		t.Fatalf("partial notification calls=%d err=%v", calls, readErr)
	}
}
