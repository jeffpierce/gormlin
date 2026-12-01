package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// namedItemRefusal stands in for openai.HTTPError after OpenAI refused an item
// replayed from history ("Item with id 'rs_…' not found", HTTP 404).
type namedItemRefusal struct{ item string }

func (e namedItemRefusal) Error() string                       { return "openai: HTTP 404 invalid_request_error param=input" }
func (e namedItemRefusal) Status() int                         { return 404 }
func (e namedItemRefusal) ReplayedHistoryItemRejected() string { return e.item }

// A chat is never stuck on its own history: a refusal naming a replayed item
// is sent once more (the adapter has dropped that item), in the same turn, and
// the account keeps sending its generated images as images afterwards.
func TestRefusedHistoryItemIsRetriedOnceWithoutDisablingImageReplay(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a := &Authority{requestPacer: newProviderPacer(0), log: log}
	op := &opState{operationID: "op-item", traceID: "trace-item", commandID: "cmd-item", configRevision: seam.ConfigRevisionInt(1)}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct-item", RouteInstanceID: "route-1",
		RouteGeneration: 1, RouteTypeID: "RT-OPENAI-API-HTTP", VendorModelID: "gpt-6.2-sol"}, Command: seam.SendCommand{MessageID: "m"}}
	wrapped := newSequencedSink(&fakeSink{}, op.configRevision, op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		started := true
		return seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}, nil
	}}
	started := true
	first := seam.DispatchOutcome{Started: &started}
	firstErr := errors.Join(namedItemRefusal{item: "rs_abc123"}, nil)
	out, _, err := a.recoverImageReplayRejection(context.Background(), &dispatchJob{op: op}, adapter, req, wrapped,
		&overflowGuardSink{down: wrapped}, first, firstErr)
	if err != nil || out.TerminalEventType != seam.StreamMessageCompleted || adapter.calls != 1 {
		t.Fatalf("retry: out=%+v err=%v calls=%d\n%s", out, err, adapter.calls, logs.String())
	}
	if _, refused := a.imageReplayRefused.Load(seam.OpaqueID("acct-item")); refused {
		t.Fatal("a refused history item turned off image replay for the account")
	}
	if line := logs.String(); !strings.Contains(line, "recovery=retry_without_item") || !strings.Contains(line, "rejected_item=rs_abc123") ||
		!strings.Contains(line, "retry_outcome=completed") {
		t.Fatalf("recovery not logged: %s", line)
	}

	// An ordinary 404 that names no replayed item is not retried.
	adapter.calls = 0
	_, _, err = a.recoverImageReplayRejection(context.Background(), &dispatchJob{op: op}, adapter, req, wrapped,
		&overflowGuardSink{down: wrapped}, first, namedItemRefusal{})
	if err == nil || adapter.calls != 0 {
		t.Fatalf("unnamed refusal retried: err=%v calls=%d", err, adapter.calls)
	}
}
