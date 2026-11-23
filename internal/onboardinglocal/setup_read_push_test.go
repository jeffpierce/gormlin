package onboardinglocal

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type globalPushSink struct{ pushes chan string }

func (s *globalPushSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic == seam.StateTopicLocalModels {
		s.pushes <- scope
	}
}

// A read that outlives the response wait is answered empty; when it finishes the global scope is pushed, so the
// page reads the real answer without a retry timer. A read that finishes in time pushes nothing.
func TestSlowSetupReadPushesGlobalScopeWhenItFinishes(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	m := &Manager{log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx}
	sink := &globalPushSink{pushes: make(chan string, 8)}
	m.SetStateChangeSink(sink)
	t.Cleanup(func() {
		stop()
		m.ensureStateDelivery().FinishProducers()
		c, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		m.stateDelivery.CloseWithin(c)
	})
	release := make(chan struct{})
	read := func(context.Context) (int, error) { <-release; return 7, nil }
	got, err := runSetupRead(m, context.Background(), &m.setupReadWorker, "k", func() (int, bool) { return 0, false }, func() int { return -1 }, read)
	if err != nil || got != -1 {
		t.Fatalf("slow read answered %d, %v; want the empty answer -1", got, err)
	}
	select {
	case s := <-sink.pushes:
		t.Fatalf("push %q before the read finished", s)
	default:
	}
	close(release)
	select {
	case s := <-sink.pushes:
		if s != "" {
			t.Fatalf("push scope = %q, want the global scope", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no global push after the slow read finished")
	}
	fast, err := runSetupRead(m, context.Background(), &m.setupReadWorker, "k2", func() (int, bool) { return 0, false }, func() int { return -1 },
		func(context.Context) (int, error) { return 9, nil })
	if err != nil || fast != 9 {
		t.Fatalf("fast read = %d, %v", fast, err)
	}
	select {
	case s := <-sink.pushes:
		t.Fatalf("fast read pushed %q", s)
	case <-time.After(200 * time.Millisecond):
	}
}
