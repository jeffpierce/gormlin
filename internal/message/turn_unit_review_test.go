package message

// Tests for the review fixes on the turn event: the durable trace parent, the
// reservation refusal and this process's stage clock.

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type durableParent struct {
	traceID seam.OpaqueID
	unitID  string
}

func (d durableParent) WorkTraceParent(context.Context) (seam.OpaqueID, string, bool) {
	return d.traceID, d.unitID, true
}

// Work the executor sends later, on its own context, joins the trace of the
// unit that admitted it (kept on the durable admission) and names that unit;
// a live parent in ctx still wins over the durable one.
func TestExecutorSentTurnJoinsTheAdmittingTrace(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	parent := durableParent{traceID: seam.NewOpaqueID(), unitID: "00f067aa0ba902b7"}
	_, turn := a.startTurn(withWorkTraceParent(context.Background(), parent), seam.NewOpaqueID(), cmd)
	turn.End(nil)
	ev := w.next(t)
	if ev.TraceID != string(parent.traceID) || ev.ParentUnitID != "" || field(ev, "spawn_parent_unit_id").String() != parent.unitID {
		t.Fatalf("executor-sent turn trace=%s parent=%q spawn_parent=%v; want %s/%s", ev.TraceID, ev.ParentUnitID, field(ev, "spawn_parent_unit_id"), parent.traceID, parent.unitID)
	}
	live, owner := diag.StartUnit(context.Background(), slog.New(slog.DiscardHandler), diag.UnitSpec{Kind: "test.parent"})
	defer owner.End(nil)
	_, nested := a.startTurn(withWorkTraceParent(live, parent), seam.NewOpaqueID(), cmd)
	nested.End(nil)
	ev = w.next(t)
	if ev.TraceID != owner.TraceID() || ev.ParentUnitID != owner.UnitID() || field(ev, "spawn_parent_unit_id").Kind() != slog.KindAny {
		t.Fatalf("live parent lost: trace=%s parent=%s fields=%+v", ev.TraceID, ev.ParentUnitID, ev.Fields)
	}
}

// reservingStore refuses every GUI command reservation the way the
// conversation store refuses a command that was already admitted.
type reservingStore struct {
	*fakeStore
	refusal error
}

func (s *reservingStore) ReserveMessageCommand(ctx context.Context, _ seam.SendCommand) (context.Context, seam.MessageCommandReservation, error) {
	return ctx, nil, s.refusal
}

// A duplicate GUI command refused at reservation, before send, still writes
// the turn's canonical refusal; the fence holds: no provider call, no sink
// record, the store's error returned as it was.
func TestDuplicateGUICommandWritesItsRefusal(t *testing.T) {
	w := watchTurns(t)
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	duplicate := seam.TypedError{Code: seam.CodeConversationActionConflict, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Presentation: seam.PresentationUserAction, Message: "This message was already sent; it was not sent again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: "command_already_admitted"}}
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: completes}
	a := New(Config{
		Adapters:       map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter},
		Resolvers:      map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credref-turn-unit"}},
		Catalog:        Catalog{testBindingID: testBinding()},
		Store:          &reservingStore{fakeStore: store, refusal: duplicate},
		Classifier:     fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionString("test-revision-1"),
		Logger:         slog.New(w),
	})
	t.Cleanup(a.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	sink := &fakeSink{}
	_, err := a.Send(context.Background(), cmd, sink)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "command_already_admitted" {
		t.Fatalf("Send error = %v; want the store's refusal unchanged", err)
	}
	ev := w.next(t)
	w.none(t)
	if ev.Outcome != seam.UnitOutcomeRefused || ev.Effect != seam.EffectNone || ev.Cause.Code != seam.CodeConversationActionConflict ||
		field(ev, "refusal_stage").String() != "command_reservation" || field(ev, "command_id").String() != string(cmd.CommandID) ||
		ev.Level != slog.LevelInfo || ev.OperationID != "" {
		t.Fatalf("duplicate refusal = %s/%s cause=%+v level=%s op=%q fields=%+v", ev.Outcome, ev.Effect, ev.Cause, ev.Level, ev.OperationID, ev.Fields)
	}
	accepted, events, results, errs := sink.snapshot()
	if adapter.callCount() != 0 || len(accepted)+len(events)+len(results)+len(errs) != 0 {
		t.Fatalf("the fence leaked: %d provider calls, sink %d/%d/%d/%d", adapter.callCount(), len(accepted), len(events), len(results), len(errs))
	}
}

func stage(ev diag.UnitEvent, name string) (time.Duration, bool) {
	for _, s := range ev.Stages {
		if s.Name == name {
			return s.Duration, true
		}
	}
	return 0, false
}

// Turn stages use this process's own queue and pick times: a restored policy
// park's original dispatch start (an hour ago, before a restart) adds no host
// downtime, its queue wait is kept, and a turn cancelled before it was picked
// keeps its whole wait as queue time.
func TestTurnStagesUseThisProcessesClock(t *testing.T) {
	w := watchTurns(t)
	queued := time.Now()
	original := queued.Add(-time.Hour)
	for _, tc := range []struct {
		name                    string
		picked                  time.Time
		wantQueue, wantDispatch time.Duration
	}{
		{"restored", queued.Add(2 * time.Second), 2 * time.Second, 3 * time.Second},
		{"cancelled before pick", time.Time{}, 5 * time.Second, 0},
	} {
		_, turn := diag.StartUnit(context.Background(), slog.New(slog.DiscardHandler), diag.UnitSpec{Kind: turnUnitKind})
		job := &dispatchJob{op: &opState{turn: turn}, queuedAt: queued, pickedAt: tc.picked, dispatchStartedAt: &original}
		settleTurn(job, seam.OutcomeCancelled, nil, false, queued.Add(5*time.Second))
		turn.End(nil)
		ev := w.next(t)
		q, _ := stage(ev, "queue")
		d, hasDispatch := stage(ev, "dispatch")
		if q != tc.wantQueue || d != tc.wantDispatch || hasDispatch != (tc.wantDispatch != 0) {
			t.Fatalf("%s: queue=%s dispatch=%s (present %v); want %s/%s", tc.name, q, d, hasDispatch, tc.wantQueue, tc.wantDispatch)
		}
	}
}
