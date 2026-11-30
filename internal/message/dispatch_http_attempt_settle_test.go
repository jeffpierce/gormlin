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

// always503 is an instrumented adapter whose every attempt is a 503 with a
// 1 ms reset hint, so the loop retries to its limit at once.
func always503(log *slog.Logger) *fakeAdapter {
	retryAfter := int64(1)
	return &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
		ctx, unit := diag.StartUnit(ctx, log, diag.UnitSpec{Kind: "provider.fake.attempt", Module: seam.ModuleMessage})
		defer provider.EndAttempt(ctx, unit, req.Binding, &out, &err, nil)
		provider.NoteHTTPAttempt(ctx, unit) // as the real adapters do
		started := true
		unit.SetEffect(seam.EffectObserved)
		out = seam.DispatchOutcome{Started: &started, Evidence: []seam.Evidence{{Source: "anthropic.messages",
			ProviderStatus: "503", ProviderRequestID: "req-synthetic", RetryAfterMS: &retryAfter}}}
		typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff,
			Message: "Anthropic is temporarily unavailable (HTTP 503).", UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages",
				Type: "overloaded_error", ProviderStatus: "503", ProviderRequestID: "req-synthetic"}}
		out.Failure = &typed
		unit.SetCause(provider.DurableCause(typed))
		return out, typed
	}}
}

func runRetryLoop(t *testing.T, adapter seam.ProviderAdapter, log *slog.Logger) error {
	t.Helper()
	a := &Authority{requestPacer: newProviderPacer(0), log: log}
	op := &opState{operationID: "op-settle", traceID: "trace-settle", commandID: "cmd-settle", configRevision: seam.ConfigRevisionInt(9)}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct-synthetic", RouteInstanceID: "route-1",
		RouteGeneration: 1, RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}, Command: seam.SendCommand{MessageID: "m"}}
	wrapped := newSequencedSink(&fakeSink{}, op.configRevision, op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	_, err := a.dispatchWithHTTPRetry(context.Background(), &dispatchJob{op: op}, adapter, req, wrapped, wrapped)
	return err
}

// Re-review (high): an adapter attempt is superseded only once the owner has
// decided to retry it. When retries stop, the last adapter attempt ends with
// its own failure (with retry_decision). Dot pass 2 finding 2: its owner keeps
// its own failed end and names that attempt's event, so both reach every sink
// at ERROR and the operator's Recent problems holds one row.
func TestRetriesStoppedLeaveOneErrorOnTheAdapterAttempt(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedLog(&logs)
	if err := runRetryLoop(t, always503(log), log); err == nil {
		t.Fatal("dispatch recovered; want the 503s to exhaust the retries")
	}
	var owners, children []map[string]any
	errorsWritten := 0
	for _, rec := range unitRecords(t, &logs) {
		switch rec["unit_kind"] {
		case UnitKindProviderAttempt:
			owners = append(owners, rec)
		case "provider.fake.attempt":
			children = append(children, rec)
		}
		if rec["level"] == "ERROR" {
			errorsWritten++
		}
	}
	want := providerHTTPRetryLimit + 1
	if len(owners) != want || len(children) != want {
		t.Fatalf("owners=%d children=%d; want %d of each:\n%s", len(owners), len(children), want, logs.String())
	}
	for i, child := range children[:want-1] {
		if child["outcome"] != "superseded" || recordField(child, "retry_decision") != "retry" {
			t.Fatalf("retried attempt %d = %v decision=%v; want superseded after the retry decision", i+1, child["outcome"], recordField(child, "retry_decision"))
		}
	}
	last, lastOwner := children[want-1], owners[want-1]
	if last["outcome"] != "failed" || last["level"] != "ERROR" || recordField(last, "retry_decision") != "retry_exhausted" {
		t.Fatalf("last attempt = %v at %v decision=%v; want its own failure, written once", last["outcome"], last["level"], recordField(last, "retry_decision"))
	}
	if cause, _ := last["cause"].(map[string]any); cause["type"] != "overloaded_error" {
		t.Fatalf("last attempt cause = %v; want the actual 503 cause", cause)
	}
	if lastOwner["level"] != "ERROR" || !foldedInto(lastOwner, last) || recordField(lastOwner, "decision") != "retry_exhausted" {
		t.Fatalf("last owner = %v at %v cause_event_id=%v decision=%v; want its failed end naming event %v",
			lastOwner["outcome"], lastOwner["level"], lastOwner["cause_event_id"], recordField(lastOwner, "decision"), last["event_id"])
	}
	if errorsWritten != 2 || pages(ring) != 1 {
		t.Fatalf("ERROR records = %d, Recent problems rows = %d; want 2 written and 1 paged:\n%s", errorsWritten, pages(ring), logs.String())
	}
}

// Re-review (high): an owner names an adapter attempt as the outcome of record
// only when one ran; an adapter that writes no attempt event leaves the owner
// as the record of the failure. Dot pass 1 finding 2: with no adapter event
// and no Started, nothing shows whether a request went out, so the effect is
// unknown, not none.
func TestOwnerIsTheRecordWhenNoAdapterAttemptRan(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{}, errors.New("refused before any request (synthetic)")
	}}
	_ = runRetryLoop(t, adapter, log)
	recs := unitRecords(t, &logs)
	if len(recs) != 1 || recs[0]["unit_kind"] != UnitKindProviderAttempt {
		t.Fatalf("records = %d; want the one owner record:\n%s", len(recs), logs.String())
	}
	owner := recs[0]
	if recordField(owner, "outcome_of_record") != "provider_attempt" || owner["outcome"] != "failed" || owner["effect_state"] != "unknown" {
		t.Fatalf("owner = %v/%v of_record=%v; want it to be the failure's record", owner["outcome"], owner["effect_state"], recordField(owner, "outcome_of_record"))
	}
}

// Re-review (medium): a dispatch outside the retry loop (an MCP server's
// sampling request) is not counted, held or settled by an owner above it, and
// its attempt names its purpose, its requester and the revision.
func TestDispatchIdentityDetachesFromTheOwnerAbove(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	record := &provider.AttemptRecord{}
	ctx := provider.WithHTTPAttempt(context.Background(), provider.HTTPAttempt{Owner: UnitKindProviderAttempt, Attempt: 2, Record: record})
	ctx = provider.WithDispatchIdentity(ctx, provider.DispatchIdentity{Purpose: "mcp_sampling", RequestedBy: "server-synthetic", ConfigRevision: "9"})
	_, _ = always503(log).Dispatch(ctx, seam.DispatchRequest{Binding: seam.BindingCoordinate{RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}}, &fakeSink{})
	recs := unitRecords(t, &logs)
	if record.AdapterRan() || len(recs) != 1 {
		t.Fatalf("owner counted the sampling attempt (%v) or it was held (records=%d)", record.AdapterRan(), len(recs))
	}
	rec := recs[0]
	if recordField(rec, "owner_attempt") != nil || recordField(rec, "dispatch_purpose") != "mcp_sampling" ||
		recordField(rec, "requested_by") != "server-synthetic" || recordField(rec, "config_revision") != "9" {
		t.Fatalf("sampling attempt fields = %v", rec["fields"])
	}
}
