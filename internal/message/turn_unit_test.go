package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// turnEvents records every message.turn unit event through diag's listener
// and every record through the Authority's logger, so a test can count both.
type turnEvents struct {
	mu      sync.Mutex
	events  []diag.UnitEvent
	records []string
	lines   []string
	alerts  []string // records at WARN or above
	ended   chan diag.UnitEvent
	// parents maps every other unit's id to its parent's id, so a test can
	// check that a unit the dispatch started hangs under the turn.
	parents map[string]string
}

func watchTurns(t *testing.T) *turnEvents {
	t.Helper()
	w := &turnEvents{ended: make(chan diag.UnitEvent, 8), parents: map[string]string{}}
	diag.SetUnitListener(func(ev diag.UnitEvent) {
		if ev.Kind != turnUnitKind {
			w.mu.Lock()
			w.parents[ev.UnitID] = ev.ParentUnitID
			w.mu.Unlock()
			return
		}
		w.mu.Lock()
		w.events = append(w.events, ev)
		w.mu.Unlock()
		w.ended <- ev
	})
	t.Cleanup(func() { diag.SetUnitListener(nil) })
	return w
}

func (w *turnEvents) Enabled(context.Context, slog.Level) bool { return true }
func (w *turnEvents) WithAttrs([]slog.Attr) slog.Handler       { return w }
func (w *turnEvents) WithGroup(string) slog.Handler            { return w }
func (w *turnEvents) Handle(_ context.Context, r slog.Record) error {
	var line bytes.Buffer
	_ = slog.NewJSONHandler(&line, nil).Handle(context.Background(), r.Clone())
	w.mu.Lock()
	w.records = append(w.records, r.Message)
	w.lines = append(w.lines, line.String())
	if r.Level >= slog.LevelWarn {
		w.alerts = append(w.alerts, r.Message)
	}
	w.mu.Unlock()
	return nil
}

func (w *turnEvents) next(t *testing.T) diag.UnitEvent {
	t.Helper()
	select {
	case ev := <-w.ended:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no message.turn event was written")
		return diag.UnitEvent{}
	}
}

func (w *turnEvents) none(t *testing.T) {
	t.Helper()
	select {
	case ev := <-w.ended:
		t.Fatalf("a second turn event was written: %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func field(ev diag.UnitEvent, key string) slog.Value {
	for _, f := range ev.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return slog.Value{}
}

func turnRig(t *testing.T, w *turnEvents, behavior func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error)) (*Authority, seam.SendCommand) {
	t.Helper()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	a := New(Config{
		Adapters:       map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: &fakeAdapter{bindingID: testBindingID, behavior: behavior}},
		Resolvers:      map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credref-turn-unit"}},
		Catalog:        Catalog{testBindingID: testBinding()},
		Store:          store,
		Classifier:     fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionString("test-revision-1"),
		Logger:         slog.New(w),
	})
	t.Cleanup(a.Close)
	return a, newTestCommand(conversationID, headID, 1)
}

func completes(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
}

// A completed turn writes exactly one event, after its commit, carrying the
// operation's own ids; the dispatch runs under the turn, so a provider attempt
// or tool call it starts is the turn's child; no narrative line replaces it.
func TestTurnWritesOneEventAfterCommit(t *testing.T) {
	w := watchTurns(t)
	var dispatchUnit *diag.Unit
	a, cmd := turnRig(t, w, func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		dispatchUnit = diag.UnitFrom(ctx)
		return completes(ctx, req, sink)
	})
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("Send = %+v, %v", accepted, err)
	}
	ev := w.next(t)
	w.none(t)
	if ev.Outcome != seam.UnitOutcomeCompleted || ev.Effect != seam.EffectCommitted || ev.ParentUnitID != "" {
		t.Fatalf("turn ended %s/%s parent=%q; want completed/committed at a root", ev.Outcome, ev.Effect, ev.ParentUnitID)
	}
	if ev.OperationID != accepted.OperationID || ev.TraceID != string(accepted.TraceID) || !diag.ValidTraceID(ev.TraceID) {
		t.Fatalf("turn ids operation=%s trace=%s; want the acceptance's %s/%s", ev.OperationID, ev.TraceID, accepted.OperationID, accepted.TraceID)
	}
	// The adapter runs under its provider attempt (message.provider_attempt),
	// which is the turn's child; either shape keeps the dispatch under the turn.
	w.mu.Lock()
	dispatchParent := w.parents[dispatchUnit.UnitID()]
	w.mu.Unlock()
	if dispatchUnit == nil || (dispatchUnit.UnitID() != ev.UnitID && dispatchParent != ev.UnitID) {
		t.Fatalf("the dispatch context did not carry the turn unit or a child of it (unit %q, parent %q, turn %q)", dispatchUnit.UnitID(), dispatchParent, ev.UnitID)
	}
	if field(ev, "decision").String() != "accepted" || field(ev, "wire_outcome").String() != "completed" || field(ev, "conversation_head_id").String() == "" {
		t.Fatalf("turn fields lack the acceptance or the commit: %+v", ev.Fields)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, msg := range w.records {
		switch msg {
		case "message: accepted", "message.send.acceptance", "message: committed", "message: receipt recorded":
			t.Fatalf("the replaced line %q is still written", msg)
		}
	}
}

// A send made under another unit (nested work) inherits its trace and names
// it as parent, instead of minting a fresh trace.
func TestNestedTurnInheritsTheParentTrace(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	ctx, parent := diag.StartUnit(context.Background(), slog.New(slog.DiscardHandler), diag.UnitSpec{Kind: "test.parent"})
	defer parent.End(nil)
	accepted, err := a.Send(ctx, cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("Send = %+v, %v", accepted, err)
	}
	ev := w.next(t)
	if string(accepted.TraceID) != parent.TraceID() || ev.TraceID != parent.TraceID() || ev.ParentUnitID != parent.UnitID() {
		t.Fatalf("nested turn trace=%s parent=%s; want %s/%s", ev.TraceID, ev.ParentUnitID, parent.TraceID(), parent.UnitID())
	}
}

// A refused send ends its turn in send, refused with no effect and the typed
// cause; nothing is queued, so finalize writes no second event. A routine
// refusal stays at INFO under the floor.
func TestRefusedTurnEndsInSend(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	cmd.ModelBindingID = "mb-not-in-the-catalog"
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceRejected || accepted.Error == nil {
		t.Fatalf("Send = %+v, %v; want a rejection", accepted, err)
	}
	ev := w.next(t)
	w.none(t)
	if ev.Outcome != seam.UnitOutcomeRefused || ev.Effect != seam.EffectNone || ev.Cause.Code != accepted.Error.Code ||
		field(ev, "refusal_stage").String() != "validation" {
		t.Fatalf("refused turn = %s/%s cause=%+v fields=%+v", ev.Outcome, ev.Effect, ev.Cause, ev.Fields)
	}
	// The caller fixes a missing binding, so the refusal is routine: INFO,
	// following the floor, and not in Recent problems.
	if accepted.Error.Presentation != seam.PresentationUserAction || ev.Level != slog.LevelInfo || ev.MustRecord || ev.OperatorActionable {
		t.Fatalf("routine refusal written at %s must=%v actionable=%v (presentation %s)", ev.Level, ev.MustRecord, ev.OperatorActionable, accepted.Error.Presentation)
	}
}

// A dispatch that fails after the fake store took a partial commit ends the
// turn partial, with the classifier's typed cause; the wire outcome stays a
// field beside it.
func TestFailedTurnKeepsItsCause(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{}, errors.New("provider refused the request")
	})
	if _, err := a.Send(context.Background(), cmd, &fakeSink{}); err != nil {
		t.Fatal(err)
	}
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomePartial || ev.Cause.IsZero() || ev.Cause.Code == "" ||
		field(ev, "wire_outcome").String() != string(seam.OutcomeInterrupted) {
		t.Fatalf("failed turn = %s cause=%+v fields=%+v; want partial with a typed cause", ev.Outcome, ev.Cause, ev.Fields)
	}
}
