package message

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Stop after partial work was saved is the operator's own act: the turn is
// cancelled, not a must-record failure, and both facts stay on the event.
func TestStoppedTurnWithSavedPartialIsCancelled(t *testing.T) {
	w := watchTurns(t)
	started := make(chan struct{})
	a, cmd := turnRig(t, w, func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		_ = sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID})
		close(started)
		<-ctx.Done()
		return seam.DispatchOutcome{}, ctx.Err()
	})
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := a.Cancel(context.Background(), accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeCancelled || ev.MustRecord || ev.Level != slog.LevelInfo ||
		field(ev, "wire_outcome").String() != string(seam.OutcomeCancelled) || !field(ev, "partial_committed").Bool() ||
		ev.Effect != seam.EffectCommitted {
		t.Fatalf("stopped turn = %s effect=%s level=%s fields=%+v; want cancelled, committed, wire cancelled, partial_committed", ev.Outcome, ev.Effect, ev.Level, ev.Fields)
	}
}

// A send refused because the authority is shutting down asks no operator to
// refresh provider settings: it is a routine refusal with a shutdown cause.
func TestSendDuringShutdownIsARoutineRefusal(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	a.Close()
	_, err := a.Send(context.Background(), cmd, &fakeSink{})
	typed, ok := err.(seam.TypedError)
	if !ok || typed.Presentation == seam.PresentationOperatorAttention || typed.UnderlyingCause.Type != seam.HostShutdownCauseType {
		t.Fatalf("send after close err = %#v; want a non-operator refusal with the host_shutdown cause", err)
	}
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeRefused || ev.OperatorActionable || ev.MustRecord || ev.Level != slog.LevelInfo || ev.Cause.Type != seam.HostShutdownCauseType {
		t.Fatalf("refused turn = %s actionable=%v cause=%+v; want refused, not actionable, host_shutdown", ev.Outcome, ev.OperatorActionable, ev.Cause)
	}
}
