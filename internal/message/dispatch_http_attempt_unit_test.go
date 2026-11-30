package message

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitRecords decodes every unit.end record the logger wrote.
func unitRecords(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var decoded map[string]any
		if json.Unmarshal([]byte(line), &decoded) == nil && decoded["msg"] == diag.UnitEventMessage {
			out = append(out, decoded)
		}
	}
	return out
}

func recordField(rec map[string]any, key string) any {
	fields, _ := rec["fields"].(map[string]any)
	return fields[key]
}

// A 503 then a success: the discarded POST is a superseded attempt whose cause
// is the actual HTTP failure, the retry names it back, each adapter attempt is
// a child of its owner attempt, and nothing reaches ERROR or WARN. Checked in
// the records the logger wrote.
func TestHTTPRetryCorrelatesSupersededAttemptAndRecovery(t *testing.T) {
	const prompt = "synthetic-private-prompt-7f3a" // must never reach a record
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	retryAfter := int64(1)
	calls := 0
	adapter := &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
		calls++
		ctx, unit := diag.StartUnit(ctx, log, diag.UnitSpec{Kind: "provider.fake.attempt", Module: seam.ModuleMessage})
		defer provider.EndAttempt(ctx, unit, req.Binding, &out, &err, nil)
		provider.NoteHTTPAttempt(ctx, unit)
		started := true
		if calls == 1 {
			unit.SetEffect(seam.EffectObserved)
			out = seam.DispatchOutcome{Started: &started, Evidence: []seam.Evidence{{Source: "anthropic.messages",
				ProviderStatus: "503", ProviderRequestID: "req-synthetic-1", RetryAfterMS: &retryAfter}}}
			// A provider's error body can echo the prompt: it reaches only the
			// underlying message, which no record may carry.
			typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
				Retryability: seam.RetrySafeAfterBackoff, Message: "Anthropic is temporarily unavailable (HTTP 503).",
				UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "overloaded_error",
					ProviderStatus: "503", ProviderRequestID: "req-synthetic-1", Message: "overloaded while reading: " + prompt}}
			out.Failure = &typed
			unit.SetCause(provider.DurableCause(typed))
			return out, typed
		}
		unit.SetEffect(seam.EffectCommitted)
		if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, Terminal: true}); err != nil {
			return out, err
		}
		return seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageCompleted,
			Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "200", ProviderRequestID: "req-synthetic-2"}}}, nil
	}}
	a := &Authority{requestPacer: newProviderPacer(0), log: log}
	op := &opState{operationID: "op-retry", traceID: "trace-retry", commandID: "cmd-retry", configRevision: seam.ConfigRevisionInt(41)}
	job := &dispatchJob{op: op}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct-synthetic", RouteInstanceID: "route-1",
		RouteGeneration: 3, RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}, Command: seam.SendCommand{MessageID: "m"}}
	wrapped := newSequencedSink(&fakeSink{}, op.configRevision, op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	if _, err := a.dispatchWithHTTPRetry(context.Background(), job, adapter, req, wrapped, wrapped); err != nil {
		t.Fatalf("dispatch = %v; want the retry to recover", err)
	}
	if strings.Contains(logs.String(), prompt) {
		t.Fatalf("a record kept the synthetic prompt text: %s", logs.String())
	}
	var owners, children []map[string]any
	for _, rec := range unitRecords(t, &logs) {
		switch rec["unit_kind"] {
		case UnitKindProviderAttempt:
			owners = append(owners, rec)
		case "provider.fake.attempt":
			children = append(children, rec)
		}
		if rec["level"] != "INFO" {
			t.Errorf("%v %v written at %v; a recovered 503 is routine", rec["unit_kind"], rec["outcome"], rec["level"])
		}
	}
	if len(owners) != 2 || len(children) != 2 {
		t.Fatalf("owner attempts=%d adapter attempts=%d; want two of each:\n%s", len(owners), len(children), logs.String())
	}
	first, second := owners[0], owners[1]
	// The adapter's event is the record of the send; the owner names it.
	if first["outcome"] != "superseded" || recordField(first, "send_effect") != "observed" ||
		recordField(first, "effect_unit_id") != children[0]["unit_id"] {
		t.Fatalf("first attempt = %v send_effect=%v; want superseded, naming the observed send of %v",
			first["outcome"], recordField(first, "send_effect"), children[0]["unit_id"])
	}
	cause, _ := first["cause"].(map[string]any)
	chain, _ := json.Marshal(cause["chain"])
	if cause["type"] != "service_unavailable" || !strings.Contains(string(chain), "provider_status=503") ||
		!strings.Contains(string(chain), "provider_request_id=req-synthetic-1") {
		t.Fatalf("superseded cause = %v; want the actual 503 and its request id", cause)
	}
	if second["outcome"] != "completed" || recordField(second, "retry_of_unit_id") != first["unit_id"] ||
		recordField(second, "decision") != "recovered" {
		t.Fatalf("retry = %v retry_of=%v decision=%v; want completed, naming the superseded attempt %v",
			second["outcome"], recordField(second, "retry_of_unit_id"), recordField(second, "decision"), first["unit_id"])
	}
	for i, child := range children {
		if child["parent_unit_id"] != owners[i]["unit_id"] {
			t.Fatalf("adapter attempt %d parent=%v; want owner %v", i+1, child["parent_unit_id"], owners[i]["unit_id"])
		}
		if recordField(child, "config_revision") != "41" || recordField(child, "owner_attempt") != float64(i+1) {
			t.Fatalf("adapter attempt %d revision=%v owner_attempt=%v", i+1, recordField(child, "config_revision"), recordField(child, "owner_attempt"))
		}
	}
	if children[0]["outcome"] != "superseded" || recordField(children[0], "retry_owner") != UnitKindProviderAttempt {
		t.Fatalf("handed-off adapter attempt = %v owner=%v; want superseded for the owner to decide",
			children[0]["outcome"], recordField(children[0], "retry_owner"))
	}
	if strings.Contains(logs.String(), "provider HTTP attempt") {
		t.Fatalf("the replaced receipt line is still written: %s", logs.String())
	}
}
