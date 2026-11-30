package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// terminalRefusingSink delivers everything but the terminal event.
type terminalRefusingSink struct{ *fakeSink }

func (s terminalRefusingSink) Emit(ev seam.StreamEvent) error {
	if ev.EventType.Terminal() {
		return errors.New("conversation sink closed (synthetic)")
	}
	return s.fakeSink.Emit(ev)
}

func runRetryLoopWith(t *testing.T, ctx context.Context, adapter seam.ProviderAdapter, log *slog.Logger, down Sink) {
	t.Helper()
	a := &Authority{requestPacer: newProviderPacer(0), log: log}
	op := &opState{operationID: "op-r3", traceID: "trace-r3", commandID: "cmd-r3", configRevision: seam.ConfigRevisionInt(9)}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct-synthetic", RouteInstanceID: "route-1",
		RouteGeneration: 1, RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}, Command: seam.SendCommand{MessageID: "m"}}
	wrapped := newSequencedSink(down, op.configRevision, op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	_, _ = a.dispatchWithHTTPRetry(ctx, &dispatchJob{op: op}, adapter, req, wrapped, wrapped)
}

// instrumented runs body as an adapter attempt the owner counts and holds.
func instrumented(log *slog.Logger, body func(ctx context.Context, unit *diag.Unit, sink seam.StreamSink) (seam.DispatchOutcome, error)) *fakeAdapter {
	return &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
		ctx, unit := diag.StartUnit(ctx, log, diag.UnitSpec{Kind: "provider.fake.attempt", Module: seam.ModuleMessage})
		defer provider.EndAttempt(ctx, unit, req.Binding, &out, &err, nil)
		provider.NoteHTTPAttempt(ctx, unit)
		return body(ctx, unit, sink)
	}}
}

func byKind(t *testing.T, logs *bytes.Buffer, kind string) []map[string]any {
	var out []map[string]any
	for _, rec := range unitRecords(t, logs) {
		if rec["unit_kind"] == kind {
			out = append(out, rec)
		}
	}
	return out
}

// Round 3 finding 2: a Stop during the retry wait sends no retry, so the
// failed adapter attempt keeps its own failure; it is not superseded. The time
// it was held for the decision is its own stage.
func TestStopDuringRetryWaitKeepsTheFailure(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := int64(2000)
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		defer cancel() // the operator presses Stop as the 503 comes back
		started := true
		typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff,
			UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "overloaded_error", ProviderStatus: "503"}}
		unit.SetCause(provider.DurableCause(typed))
		return seam.DispatchOutcome{Started: &started, Failure: &typed, Evidence: []seam.Evidence{{Source: "anthropic.messages",
			ProviderStatus: "503", ProviderRequestID: "req-synthetic", RetryAfterMS: &wait}}}, typed
	})
	runRetryLoopWith(t, ctx, adapter, log, &fakeSink{})
	children, owners := byKind(t, &logs, "provider.fake.attempt"), byKind(t, &logs, UnitKindProviderAttempt)
	if len(children) != 1 || len(owners) != 1 {
		t.Fatalf("children=%d owners=%d; want one of each:\n%s", len(children), len(owners), logs.String())
	}
	child := children[0]
	stages, _ := child["stage_ms"].(map[string]any)
	if child["outcome"] != "failed" || recordField(child, "retry_decision") != "retry_wait_cancelled" || stages["held_for_owner"] == nil {
		t.Fatalf("attempt = %v decision=%v stages=%v; want its own failure after a cancelled wait",
			child["outcome"], recordField(child, "retry_decision"), stages)
	}
	if owners[0]["outcome"] != "cancelled" {
		t.Fatalf("owner = %v; want cancelled", owners[0]["outcome"])
	}
}

// Round 3 finding 3: an adapter that cannot tell whether its send reached the
// host leaves Started unset; its owner keeps that it saw the effect unknown,
// not observed. Dot pass 1 finding 3: the adapter's event writes the one alert
// for it, and the owner names that event rather than paging again.
func TestOwnerKeepsAnUncertainSendUnknown(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		unit.SetEffect(seam.EffectUnknown)
		return seam.DispatchOutcome{}, errors.New("connection reset after the request was written (synthetic)")
	})
	runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
	owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
	if len(owners) != 1 || len(children) != 1 || recordField(owners[0], "send_effect") != "unknown" ||
		recordField(owners[0], "effect_unit_id") != children[0]["unit_id"] || owners[0]["level"] != "INFO" {
		t.Fatalf("owner records = %v; want send_effect unknown naming the adapter event, no second alert:\n%s", owners, logs.String())
	}
}

// Round 3 finding 3: a reply the adapter completed but the owner could not
// deliver is the owner's own failure, kept with its cause.
func TestUndeliveredReplyFailsTheOwner(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		started := true
		unit.SetEffect(seam.EffectCommitted)
		_ = sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamContentDelta, MessageID: "m"})
		_ = sink.Emit(seam.StreamEvent{Sequence: 2, EventType: seam.StreamMessageCompleted, MessageID: "m", Terminal: true})
		return seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageCompleted}, nil
	})
	runRetryLoopWith(t, context.Background(), adapter, log, terminalRefusingSink{&fakeSink{}})
	owners := byKind(t, &logs, UnitKindProviderAttempt)
	if len(owners) != 1 {
		t.Fatalf("owners = %d:\n%s", len(owners), logs.String())
	}
	cause, _ := owners[0]["cause"].(map[string]any)
	if owners[0]["outcome"] != "failed" || owners[0]["effect_state"] != "committed" || cause["type"] != "delivery_failed" {
		t.Fatalf("owner = %v/%v cause=%v; want failed delivery of a committed reply", owners[0]["outcome"], owners[0]["effect_state"], cause)
	}
}

// Round 3 finding 5: a typed failure returned with a nil Go error (codex's
// captured-transport refusal) is a failure with its cause, not completed.
func TestTypedFailureWithNilErrorIsNotCompleted(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseTransport,
			UnderlyingCause: seam.UnderlyingCause{Source: "codex.transport", Type: "captured_transport_unsupported"}}
		return seam.DispatchOutcome{Failure: &typed}, nil
	}}
	runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
	owners := byKind(t, &logs, UnitKindProviderAttempt)
	if len(owners) != 1 {
		t.Fatalf("owners = %d:\n%s", len(owners), logs.String())
	}
	cause, _ := owners[0]["cause"].(map[string]any)
	if owners[0]["outcome"] != "failed" || cause["type"] != "captured_transport_unsupported" {
		t.Fatalf("owner = %v cause=%v; want failed with the typed cause", owners[0]["outcome"], cause)
	}
}
