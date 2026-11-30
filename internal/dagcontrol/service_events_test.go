package dagcontrol

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type eventLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *eventLog) passes(cause string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, line := range strings.Split(l.buf.String(), "\n") {
		if strings.Contains(line, `msg=unit.end`) && strings.Contains(line, `unit_kind=dag.pass`) && strings.Contains(line, cause) {
			n++
		}
	}
	return n
}

// eventService starts the service over an empty profile. runWritten reports a job-file write the way the jobs
// home does; holds are installed before the host is ready, so the loop owns them from its first pass.
func eventService(t *testing.T, holds map[seam.OpaqueID]holdState) (*Service, *eventLog, func(string)) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	out := &eventLog{}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	conv := conversation.NewStore(h, log)
	if err = conv.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	dagStore, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conv, Configuration: config.NewAuthority(config.Config{}, nil), Lifetime: ctx})
	if err != nil {
		t.Fatal(err)
	}
	msg := message.New(message.Config{})
	t.Cleanup(msg.Close)
	var mu sync.Mutex
	var written func(string)
	ready := make(chan struct{})
	s, err := New(ctx, Config{Store: dagStore, Conversations: conv, Messages: msg, Logger: log, Ready: ready,
		RunChanges: func(fn func(string)) func() { mu.Lock(); written = fn; mu.Unlock(); return func() {} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for run, hold := range holds {
		s.holds[run] = hold // before ready: the loop has not read them yet
	}
	close(ready)
	waitUntil(t, "the catch-up pass", func() bool { return out.passes("catch_up") == 1 })
	return s, out, func(kind string) { mu.Lock(); fn := written; mu.Unlock(); fn(kind) }
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within three seconds", what)
		}
	}
}

// An idle service does nothing: after its catch-up pass no pass runs while nothing changes. A run file
// written wakes one pass promptly; a write of another kind of job does not.
func TestDAGServiceIsIdleUntilARunIsWritten(t *testing.T) {
	s, out, runWritten := eventService(t, nil)
	time.Sleep(50 * time.Millisecond)
	passes := s.passes.Load()
	time.Sleep(400 * time.Millisecond)
	if got := s.passes.Load(); got != passes {
		t.Fatalf("an idle DAG service ran %d passes with nothing changed", got-passes)
	}
	if at := s.book.nextRetry(); !at.IsZero() {
		t.Fatalf("an idle DAG service armed a retry for %v", time.Until(at))
	}
	runWritten("command")
	time.Sleep(200 * time.Millisecond)
	if got := s.passes.Load(); got != passes {
		t.Fatalf("a command job write ran %d DAG passes; it changes no run", got-passes)
	}
	start := time.Now()
	runWritten("dag")
	waitUntil(t, "a pass for the written run", func() bool { return out.passes("run_written") == 1 })
	t.Logf("a run write woke a pass %v later", time.Since(start).Round(time.Millisecond))
	time.Sleep(300 * time.Millisecond)
	if got := s.passes.Load(); got != passes+1 {
		t.Fatalf("one run write ran %d passes, want 1", got-passes)
	}
}

// A held run is passed again when its backoff is due, with no other event, and the expired hold does not fire
// again. A run parked on a conversation that no longer exists has no timer: it waits for one to come back.
func TestDAGHeldRunIsPassedWhenItsBackoffIsDue(t *testing.T) {
	now := time.Now()
	s, out, _ := eventService(t, map[seam.OpaqueID]holdState{
		"held-run":   {reason: "source_reconcile:synthetic", until: now.Add(300 * time.Millisecond), delay: time.Second},
		"parked-run": {reason: "source_reconcile:conversation_missing", until: now.Add(100 * time.Millisecond), delay: time.Second, parked: true},
	})
	waitUntil(t, "the retry of the held run", func() bool { return out.passes("retry_due") == 1 })
	if waited := time.Since(now); waited < 250*time.Millisecond {
		t.Fatalf("the retry ran %v after the holds were set: the parked run's earlier time woke it", waited)
	}
	passes := s.passes.Load()
	time.Sleep(400 * time.Millisecond)
	if got := s.passes.Load(); got != passes {
		t.Fatalf("an expired hold fired %d more passes", got-passes)
	}
}
