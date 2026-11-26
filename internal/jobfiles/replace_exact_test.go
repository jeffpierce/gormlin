package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func replacementBodyEqual(a, b []byte) bool {
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil && reflect.DeepEqual(left, right)
}

type replacementSink struct {
	store *Store
	err   error
	calls int
}

type replacementLog struct {
	store *Store
	err   error
	calls int
}

func (l *replacementLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *replacementLog) Handle(_ context.Context, record slog.Record) error {
	if record.Message != "job file replaced after exact comparison" {
		return nil
	}
	l.calls++
	lease, err := l.store.BeginPlacement("child")
	if err != nil {
		l.err = err
		return nil
	}
	lease.Release()
	return nil
}
func (l *replacementLog) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *replacementLog) WithGroup(string) slog.Handler      { return l }

func (sink *replacementSink) Changed(_ seam.StateTopic, _ string, _ int64) {
	sink.calls++
	lease, err := sink.store.BeginPlacement("child")
	if err != nil {
		sink.err = err
		return
	}
	lease.Release()
}

func replacementFixture(t *testing.T) (*Store, *filestore.Store, Job) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "child", Kind: "child", State: StateInterrupted, Cause: "retained cause", Body: []byte(`{"v":1}`)}); err != nil {
		t.Fatal(err)
	}
	job, err := s.Read("child")
	if err != nil {
		t.Fatal(err)
	}
	return s, files, job
}

func TestReplaceActiveExactDeferred(t *testing.T) {
	s, _, original := replacementFixture(t)
	sink := &replacementSink{store: s}
	s.SetStateChangeSink(sink)
	logger := &replacementLog{store: s}
	s.log = slog.New(logger)
	next := original
	next.Body = []byte(`{"v":2}`)
	next = PrepareActiveReplacement(next)
	matched, attempted, notify, err := s.ReplaceActiveIfUnchangedDeferred(context.Background(), original, next)
	if err != nil || !matched || notify == nil || sink.calls != 0 {
		t.Fatalf("matched=%v notify=%v calls=%d err=%v", matched, notify != nil, sink.calls, err)
	}
	got, err := s.Read("child")
	if err != nil || !attempted.UpdatedAt.Equal(got.UpdatedAt) || got.State != original.State || got.Cause != original.Cause || !replacementBodyEqual(got.Body, next.Body) {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if err := localJobFinish(t, func() error { notify(); return nil }); err != nil {
		t.Fatal(err)
	}
	if sink.calls != 1 || sink.err != nil || logger.calls != 1 || logger.err != nil {
		t.Fatalf("sink calls=%d reentry=%v log calls=%d reentry=%v", sink.calls, sink.err, logger.calls, logger.err)
	}
	matched, attempted, notify, err = s.ReplaceActiveIfUnchangedDeferred(context.Background(), original, next)
	if err != nil || matched || notify != nil {
		t.Fatalf("stale: matched=%v notify=%v err=%v", matched, notify != nil, err)
	}
}

func TestReplaceActiveExactPlacementAndUnreadable(t *testing.T) {
	s, files, original := replacementFixture(t)
	lease, err := s.BeginPlacement("child")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err = s.ReplaceActiveIfUnchangedDeferred(ctx, original, original)
	lease.Release()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err := s.Archive("child"); err != nil {
		t.Fatal(err)
	}
	if matched, _, notify, err := s.ReplaceActiveIfUnchangedDeferred(context.Background(), original, original); err != nil || matched || notify != nil {
		t.Fatalf("archived: %v %v %v", matched, notify != nil, err)
	}
	if err := s.Unarchive("child"); err != nil {
		t.Fatal(err)
	}
	name, err := files.Path("jobs/child/child.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if matched, _, _, err := s.ReplaceActiveIfUnchangedDeferred(context.Background(), original, original); err == nil || matched {
		t.Fatalf("unreadable: matched=%v err=%v", matched, err)
	}
}

func TestReplaceActiveExactRacesWriter(t *testing.T) {
	for i := 0; i < 20; i++ {
		s, _, original := replacementFixture(t)
		replacement := original
		replacement.Body = []byte(`{"capture":true}`)
		writer := original
		writer.Body = []byte(`{"concurrent":true}`)
		start := make(chan struct{})
		var wg sync.WaitGroup
		var writeErr, replaceErr error
		wg.Add(2)
		go func() { defer wg.Done(); <-start; writeErr = s.Write(writer) }()
		go func() {
			defer wg.Done()
			<-start
			_, replaceErr = s.ReplaceActiveIfUnchanged(context.Background(), original, replacement)
		}()
		close(start)
		wg.Wait()
		got, err := s.Read("child")
		if writeErr != nil || replaceErr != nil || err != nil || !replacementBodyEqual(got.Body, writer.Body) {
			t.Fatalf("write=%v replace=%v read=%v body=%s", writeErr, replaceErr, err, got.Body)
		}
	}
}
