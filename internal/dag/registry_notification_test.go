package dag

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reentrantDAGJobSink struct {
	store *Store
	seen  chan string
}

func (sink *reentrantDAGJobSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs {
		return
	}
	state := "missing"
	if err := sink.store.read("run", func(r *runDoc) error { state = r.State; return nil }); err != nil {
		state = err.Error()
	}
	sink.seen <- state
}

func TestDAGJobNotificationAfterRegistryProjection(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	sink := &reentrantDAGJobSink{store: s, seen: make(chan string, 1)}
	h.Jobs.SetStateChangeSink(sink)
	done := make(chan error, 1)
	go func() { done <- s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil }) }()
	select {
	case state := <-sink.seen:
		if state != "held" {
			t.Fatalf("sink saw stale run state: %s", state)
		}
	case err := <-done:
		t.Fatalf("mutation ended before its job notification: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("job notification could not reenter the DAG registry")
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDAGNotificationPanicDoesNotDropLaterNotices(t *testing.T) {
	seen := false
	notices := []func(){func() { panic("first") }, func() { seen = true }}
	defer func() {
		if recover() != "first" || !seen {
			t.Fatal("notification panic lost its original value or a later notice")
		}
	}()
	flushRunNotices(&notices)
}
