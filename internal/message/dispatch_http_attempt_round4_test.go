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

// alerts counts the unit records an operator is paged for (WARN and above).
func alerts(t *testing.T, logs *bytes.Buffer) int {
	t.Helper()
	n := 0
	for _, rec := range unitRecords(t, logs) {
		if rec["level"] == "WARN" || rec["level"] == "ERROR" {
			n++
		}
	}
	return n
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
	if len(owners) != 1 || owners[0]["effect_state"] == "observed" || recordField(owners[0], "send_effect") != "unknown" {
		t.Fatalf("owner = %v; want no observed send without a host status:\n%s", owners, logs.String())
	}
}

// Dot pass 1 finding 3: a transport failure whose retries stop is written once,
// by the held adapter attempt (ERROR, effect unknown). The owner keeps the
// uncertainty as send_effect and names that event instead of a second WARN.
func TestExhaustedTransportRetryPagesOnce(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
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
	if recordField(owners[0], "send_effect") != "unknown" || recordField(owners[0], "effect_unit_id") != children[0]["unit_id"] {
		t.Fatalf("owner fields = %v; want send_effect unknown naming %v", owners[0]["fields"], children[0]["unit_id"])
	}
	if n := alerts(t, &logs); n != 1 {
		t.Fatalf("alerts = %d; want the one ERROR:\n%s", n, logs.String())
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
