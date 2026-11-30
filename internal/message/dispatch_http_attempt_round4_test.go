package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pagedLog writes every record as JSON to logs and to a Recent problems ring,
// the operator's alert list, so a test sees both what every sink got and how
// many rows the operator is paged with.
func pagedLog(logs *bytes.Buffer) (*slog.Logger, *diag.Ring) {
	ring := diag.NewRing()
	h := diag.New(diag.NewRingHandler(ring), slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelDebug)
	return slog.New(h), ring
}

// pages is the number of unit-event rows in the Recent problems ring. Flat
// records (the pacer's route cooldown WARN) are not unit events and are left
// out; they are not part of the attempt pair this counts.
func pages(ring *diag.Ring) int {
	rows, _, _, _, _ := ring.Snapshot(0, 100)
	n := 0
	for _, row := range rows {
		if row.Attrs["event_id"] != "" {
			n++
		}
	}
	return n
}

// foldedInto reports whether the owner keeps its own failed outcome and names
// the child's event as the cause it shares, which is what folds its row.
func foldedInto(owner, child map[string]any) bool {
	return owner["outcome"] == "failed" && owner["cause_event_id"] != nil && owner["cause_event_id"] == child["event_id"]
}

// timeoutErr is a connection timeout the retry classifier calls retryable.
type timeoutErr struct{}

func (timeoutErr) Error() string {
	return "read tcp: i/o timeout after the request was written (synthetic)"
}
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// Dot pass 1 finding 2: Started true is the adapter being past its preflight,
// which can be before anything reached the host (openaicompat sets it before
// a stream sink refuses message.started). Without a host status the owner
// keeps the send unknown, not observed.
func TestStartedWithoutHostEvidenceIsNotAnObservedSend(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		started := true
		unit.SetEffect(seam.EffectNone)
		return seam.DispatchOutcome{Started: &started}, errors.New("stream sink refused message.started (synthetic)")
	})
	runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
	owners := byKind(t, &logs, UnitKindProviderAttempt)
	if len(owners) != 1 || owners[0]["effect_state"] != "unknown" {
		t.Fatalf("owner = %v; want no observed send without a host status:\n%s", owners, logs.String())
	}
}

// Dot pass 1 finding 3 and pass 2 finding 2: a transport failure whose retries
// stop pages once. The owner keeps its true end (failed, effect unknown) and
// names the held adapter attempt's event as the cause it shares, so the ring
// folds the owner's row into the attempt's.
func TestExhaustedTransportRetryPagesOnce(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedLog(&logs)
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		unit.SetEffect(seam.EffectUnknown)
		return seam.DispatchOutcome{}, timeoutErr{}
	})
	a := &Authority{requestPacer: newProviderPacer(0), log: log}
	op := &opState{operationID: "op-r4", traceID: "trace-r4", commandID: "cmd-r4", configRevision: seam.ConfigRevisionInt(9)}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct-synthetic", RouteInstanceID: "route-1",
		RouteGeneration: 1, RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}, Command: seam.SendCommand{MessageID: "m"}}
	wrapped := newSequencedSink(&fakeSink{}, op.configRevision, op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	// The retry budget is spent, so the first failure is also the last.
	st := &httpRetryState{job: &dispatchJob{op: op}, adapter: adapter, req: req, down: wrapped, wrapped: wrapped,
		totalWait: providerHTTPMaxWait}
	if _, err, retry := a.httpAttempt(context.Background(), st, 1); err == nil || retry {
		t.Fatalf("attempt = %v retry=%v; want the timeout, not retried", err, retry)
	}
	owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
	if len(owners) != 1 || len(children) != 1 || children[0]["level"] != "ERROR" {
		t.Fatalf("owners=%d children=%v; want one ERROR from the adapter attempt:\n%s", len(owners), children, logs.String())
	}
	if !foldedInto(owners[0], children[0]) || owners[0]["effect_state"] != "unknown" || owners[0]["level"] != "ERROR" {
		t.Fatalf("owner = %v; want failed, effect unknown, naming event %v", owners[0], children[0]["event_id"])
	}
	if n := pages(ring); n != 1 {
		t.Fatalf("Recent problems rows = %d; want the one row:\n%s", n, logs.String())
	}
}

// Dot pass 1 finding 4: a Stop during the retry wait whose cancelled terminal
// cannot be passed on fails the owner on that delivery failure, with the
// cancellation and the HTTP failure kept beneath it.
func TestStopDuringRetryWaitKeepsADeliveryFailure(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := int64(2000)
	adapter := instrumented(log, func(_ context.Context, _ *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		defer cancel() // the operator presses Stop as the 503 comes back
		started := true
		typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff,
			UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "overloaded_error", ProviderStatus: "503"}}
		return seam.DispatchOutcome{Started: &started, Failure: &typed, Evidence: []seam.Evidence{{Source: "anthropic.messages",
			ProviderStatus: "503", ProviderRequestID: "req-synthetic", RetryAfterMS: &wait}}}, typed
	})
	runRetryLoopWith(t, ctx, adapter, log, terminalRefusingSink{&fakeSink{}})
	owners := byKind(t, &logs, UnitKindProviderAttempt)
	if len(owners) != 1 {
		t.Fatalf("owners = %d:\n%s", len(owners), logs.String())
	}
	cause, _ := owners[0]["cause"].(map[string]any)
	chain, _ := json.Marshal(cause["chain"])
	if owners[0]["outcome"] != "failed" || cause["type"] != "delivery_failed" ||
		!strings.Contains(string(chain), "conversation sink closed") || !strings.Contains(string(chain), "retry_wait_cancelled") {
		t.Fatalf("owner = %v cause=%v; want the delivery failure with the cancelled wait beneath it", owners[0]["outcome"], cause)
	}
}
