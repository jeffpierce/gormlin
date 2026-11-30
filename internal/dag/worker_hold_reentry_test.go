package dag

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func holdReentryFixture(t *testing.T) (*Store, seam.DAGWorkerIdentity) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	run := &runDoc{RunID: "run", Principal: "principal", Parent: parent, State: "running", CreatedAt: now(),
		Tasks: []*taskDoc{{ID: "task", State: "running", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "running"}}}},
		Holds: []*holdDoc{{ID: "hold", Sequence: 1, Generation: 1, TaskID: "task", AttemptID: "attempt", OriginID: "origin", Operation: "operation", ToolCallID: "call", Standing: "worker", Config: 1, State: holdOpen, CreatedAt: now(), UpdatedAt: now()}}}
	s := &Store{homes: h, log: slog.Default(), configuration: config.NewAuthority(config.Config{}, nil), reg: registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	producer := seam.WorkProducerIdentity{Kind: producerKind, ResourceID: "run", PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	id := seam.DAGWorkerIdentity{OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker", ConfigRevision: seam.ConfigRevisionInt(1),
		Origin: seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: "origin", InvocationID: "invocation", Producer: producer}}}
	return s, id
}

func finishHoldCall(t *testing.T, call func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("worker callback reentry blocked")
		return nil
	}
}

func TestHoldReadsReenterAndRejectChangedSnapshot(t *testing.T) {
	s, id := holdReentryFixture(t)
	var calls atomic.Int32
	s.workerWaiting = func(_ seam.OpaqueID, _ string) bool {
		calls.Add(1)
		if err := s.read("run", func(*runDoc) error { return nil }); err != nil {
			panic(err)
		}
		return true
	}
	if err := finishHoldCall(t, func() error {
		hold, err := s.ReadWorkerHold(context.Background(), id, "hold")
		if err == nil && (!hold.WorkerAvailable || !hold.CanReply || !hold.CanCancel) {
			t.Errorf("hold controls: %+v", hold)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := finishHoldCall(t, func() error {
		view, err := s.QueryDAG(context.Background(), seam.DAGQuery{})
		if err == nil && (len(view.Holds) != 1 || !view.Holds[0].CanReply) {
			t.Errorf("query holds: %+v", view.Holds)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("worker callback count = %d", calls.Load())
	}
	var changed atomic.Bool
	s.workerWaiting = func(_ seam.OpaqueID, _ string) bool {
		if changed.CompareAndSwap(false, true) {
			if err := s.mutate("run", func(r *runDoc) error { r.hold("hold").Generation++; r.touch(); return nil }); err != nil {
				panic(err)
			}
		}
		return true
	}
	if err := finishHoldCall(t, func() error {
		_, err := s.ReadWorkerHold(context.Background(), id, "hold")
		if err == nil {
			return invalid("fixture", "stale hold was exposed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHoldReadAndReceiveRejectOtherActor(t *testing.T) {
	s, id := holdReentryFixture(t)
	var calls atomic.Int32
	s.workerWaiting = func(_ seam.OpaqueID, _ string) bool { calls.Add(1); return true }
	for _, edit := range []func(*seam.DAGWorkerIdentity){
		func(x *seam.DAGWorkerIdentity) { x.OperationID = "other" },
		func(x *seam.DAGWorkerIdentity) { x.ToolCallID = "other" },
		func(x *seam.DAGWorkerIdentity) { x.StandingAgentID = "other" },
		func(x *seam.DAGWorkerIdentity) { x.ConfigRevision = seam.ConfigRevisionInt(2) },
		func(x *seam.DAGWorkerIdentity) { x.Origin.Work.WorkOriginID = "other" },
		func(x *seam.DAGWorkerIdentity) { x.Origin.Work.Producer.ResourceID = "other" },
	} {
		other := id
		copyWork := *id.Origin.Work
		other.Origin.Work = &copyWork
		edit(&other)
		if _, err := s.ReadWorkerHold(context.Background(), other, "hold"); err == nil {
			t.Fatal("another worker read the hold")
		}
		if _, _, err := s.ReceiveHoldRuling(context.Background(), other, "hold", 1); err == nil {
			t.Fatal("another worker received the hold")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("foreign identity reached the worker callback")
	}
}

func TestHoldReadPreservesWorkerCallbackPanic(t *testing.T) {
	s, id := holdReentryFixture(t)
	s.workerWaiting = func(_ seam.OpaqueID, _ string) bool { panic("worker liveness panic") }
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = s.ReadWorkerHold(context.Background(), id, "hold")
	}()
	if recovered != "worker liveness panic" {
		t.Fatalf("panic=%v", recovered)
	}
	if !s.mu.TryLock() {
		t.Fatal("worker callback panic left DAG registry locked")
	}
	s.mu.Unlock()
}

type holdRefusalLogger struct {
	store *Store
	seen  chan error
}

func (h *holdRefusalLogger) Enabled(context.Context, slog.Level) bool { return true }
func (h *holdRefusalLogger) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *holdRefusalLogger) WithGroup(string) slog.Handler            { return h }
func (h *holdRefusalLogger) Handle(_ context.Context, r slog.Record) error {
	if strings.Contains(r.Message, "worker hold command refused") {
		h.seen <- h.store.read("run", func(*runDoc) error { return nil })
	}
	return nil
}

func TestHoldRefusalLoggerReentersRegistry(t *testing.T) {
	s, _ := holdReentryFixture(t)
	h := &holdRefusalLogger{store: s, seen: make(chan error, 1)}
	s.log = slog.New(h)
	cmd := seam.DAGHoldRulingCommand{CommandID: "cmd", TraceID: "trace", RunID: "run", TaskID: "task", ExpectedAttemptID: "attempt", HoldID: "hold", Action: "approve_proposal", ProposalID: "not-the-stored-proposal"}
	if err := finishHoldCall(t, func() error {
		m, err := s.RuleHold(context.Background(), cmd)
		if err != nil {
			return err
		}
		if m.Applied || m.Error == nil {
			t.Error("an approval that names no stored proposal was accepted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-h.seen:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("refusal diagnostic was not emitted")
	}
}
