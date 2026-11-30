package message

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// timeoutThenReply is an adapter whose first attempt times out after the
// request was written (send unknown) and whose second completes. before runs
// as the first attempt returns.
func timeoutThenReply(logs *bytes.Buffer, before func()) (*fakeAdapter, *slog.Logger, *diag.Ring) {
	l, ring := pagedLog(logs)
	calls := 0
	return instrumented(l, func(_ context.Context, unit *diag.Unit, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		calls++
		started := true
		if calls == 1 {
			defer before()
			unit.SetEffect(seam.EffectUnknown)
			return seam.DispatchOutcome{}, timeoutErr{}
		}
		unit.SetEffect(seam.EffectCommitted)
		if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, Terminal: true}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageCompleted,
			Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "200"}}}, nil
	}), l, ring
}

// Dot pass 3 finding 1: a timeout that is retried is one cause. The adapter
// attempt and its owner both end superseded with the send unknown, at WARN,
// each with its own cause; the owner links the attempt's event, so the
// operator's Recent problems holds one row for it.
func TestRetriedTimeoutPagesOnce(t *testing.T) {
	var logs bytes.Buffer
	adapter, log, ring := timeoutThenReply(&logs, func() {})
	runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
	owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
	if len(owners) != 2 || len(children) != 2 {
		t.Fatalf("owners=%d children=%d; want a retry and its recovery:\n%s", len(owners), len(children), logs.String())
	}
	owner, child := owners[0], children[0]
	for _, rec := range []map[string]any{owner, child} {
		if rec["outcome"] != "superseded" || rec["effect_state"] != "unknown" || rec["level"] != "WARN" {
			t.Fatalf("%v = %v/%v at %v; want superseded, unknown, WARN", rec["unit_kind"], rec["outcome"], rec["effect_state"], rec["level"])
		}
	}
	ownCause, _ := owner["cause"].(map[string]any)
	childCause, _ := child["cause"].(map[string]any)
	if owner["cause_event_id"] != child["event_id"] || ownCause["type"] == nil || ownCause["type"] == childCause["type"] {
		t.Fatalf("owner cause_event_id=%v cause=%v; want its own cause, linked to event %v", owner["cause_event_id"], ownCause, child["event_id"])
	}
	if n := pages(ring); n != 1 {
		t.Fatalf("Recent problems rows = %d; want 1:\n%s", n, logs.String())
	}
}

// A Stop during the wait after a timeout: the held attempt keeps its own
// failure, and the owner, cancelled with the send unknown, links it, so the
// one cause pages once.
func TestStopAfterATimeoutPagesOnce(t *testing.T) {
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	adapter, log, ring := timeoutThenReply(&logs, cancel)
	runRetryLoopWith(t, ctx, adapter, log, &fakeSink{})
	owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
	if len(owners) != 1 || len(children) != 1 || children[0]["outcome"] != "failed" {
		t.Fatalf("owners=%d children=%v; want one held attempt that kept its failure:\n%s", len(owners), children, logs.String())
	}
	if owners[0]["effect_state"] != "unknown" || owners[0]["cause_event_id"] != children[0]["event_id"] || pages(ring) != 1 {
		t.Fatalf("owner = %v, %d rows; want effect unknown linked to event %v, one row", owners[0], pages(ring), children[0]["event_id"])
	}
}
