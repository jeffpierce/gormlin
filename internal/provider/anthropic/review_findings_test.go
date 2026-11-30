package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Synthetic values only: no record may carry the prompt text.
const reviewPrompt = "synthetic-anthropic-prompt-91c2"

type failingUsage struct{}

func (failingUsage) BeforeEffect(context.Context, seam.UsageEffect) error { return nil }
func (failingUsage) Observe(context.Context, seam.UsageObservation) error {
	return errors.New("usage store write failed (synthetic)")
}

// attemptRecords runs one Dispatch against replies and returns the attempt
// unit.end records the adapter's logger wrote.
func attemptRecords(t *testing.T, ctx context.Context, req seam.DispatchRequest, replies ...func(http.ResponseWriter)) ([]map[string]any, string) {
	t.Helper()
	return attemptRecordsSink(t, ctx, req, &thinkingSink{}, replies...)
}

// attemptRecordsSink is attemptRecords with the stream sink given.
func attemptRecordsSink(t *testing.T, ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, replies ...func(http.ResponseWriter)) ([]map[string]any, string) {
	t.Helper()
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("request-id", fmt.Sprintf("req-synthetic-%d", n+1))
		replies[n](w)
		n++
	}))
	defer server.Close()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := NewAdapterAtBase("b", server.Client(), server.URL, preflightCodec(func(seam.DispatchRequest) ([]byte, error) {
		return []byte(`{"model":"claude-review-test","max_tokens":2048,"stream":true,"messages":[]}`), nil
	}), NewSSECodec(nil), log)
	if req.Credential == nil {
		req.Credential = betaCredential{}
	}
	_, _ = adapter.Dispatch(ctx, req, sink)
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == diag.UnitEventMessage && rec["unit_kind"] == UnitKindAttempt {
			out = append(out, rec)
		}
	}
	return out, logs.String()
}

func field(rec map[string]any, key string) any {
	fields, _ := rec["fields"].(map[string]any)
	return fields[key]
}

func causeOf(rec map[string]any) (map[string]any, string) {
	c, _ := rec["cause"].(map[string]any)
	chain, _ := json.Marshal(c["chain"])
	return c, string(chain)
}

func reply(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// Finding 4: an HTTP rejection whose usage write also failed keeps both: the
// provider's cause and the lost usage record, which an operator must act on.
// Finding 1: the error body echoes the prompt; no record keeps it.
func TestHTTPRejectionKeepsUsageWriteFailureAndNoProviderText(t *testing.T) {
	recs, logs := attemptRecords(t, context.Background(), seam.DispatchRequest{UsageObserver: failingUsage{}},
		reply(400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad request near `+reviewPrompt+`"}}`))
	if strings.Contains(logs, reviewPrompt) {
		t.Fatalf("a record kept provider text: %s", logs)
	}
	if len(recs) != 1 {
		t.Fatalf("attempt records = %d, want 1:\n%s", len(recs), logs)
	}
	rec := recs[0]
	_, chain := causeOf(rec)
	if field(rec, "usage_observation_error") != "usage store write failed (synthetic)" ||
		!strings.Contains(chain, "usage_observation_error: usage store write failed (synthetic)") {
		t.Fatalf("usage failure lost: fields=%v chain=%s", rec["fields"], chain)
	}
	if rec["level"] == "INFO" {
		t.Fatalf("lost usage record written at INFO")
	}
}

// Finding 8: a mid-stream provider error event names its typed failure on the
// attempt event (code, phase, retryability as midStreamFailure words them),
// not the raw SSE error.
func TestMidStreamProviderErrorKeepsTypedFailure(t *testing.T) {
	sse := strings.Join([]string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg-1","usage":{}}}`,
		`event: error` + "\n" + `data: {"type":"error","error":{"type":"overloaded_error","message":"overloaded near ` + reviewPrompt + `"}}`,
	}, "\n\n") + "\n\n"
	recs, logs := attemptRecords(t, context.Background(), seam.DispatchRequest{}, reply(200, sse))
	if strings.Contains(logs, reviewPrompt) {
		t.Fatalf("a record kept provider text: %s", logs)
	}
	if len(recs) != 1 {
		t.Fatalf("attempt records = %d, want 1:\n%s", len(recs), logs)
	}
	cause, chain := causeOf(recs[0])
	if cause["code"] != string(seam.CodeProviderRejected) || cause["retryability"] != string(seam.RetrySafeAfterBackoff) ||
		cause["phase"] != string(seam.PhaseProvider) || cause["type"] != "overloaded_error" || !strings.Contains(chain, "reason=overloaded") {
		t.Fatalf("mid-stream cause = %v chain=%s; want the typed overloaded failure", cause, chain)
	}
}

// Finding 7: a documented replay is its own attempt and keeps the account,
// route generation and the turn's configuration revision.
func TestReplayedAttemptKeepsBindingAndConfigRevision(t *testing.T) {
	ctx := provider.WithHTTPAttempt(context.Background(), provider.HTTPAttempt{Owner: "message.provider_attempt", Attempt: 1, ConfigRevision: "77"})
	recs, logs := attemptRecords(t, ctx, seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct-synthetic",
		RouteInstanceID: "route-synthetic", RouteGeneration: 5, VendorModelID: "claude-review-test"}},
		reply(400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 2048 > 1024, which is the maximum allowed number of output tokens for claude-review-test"}}`),
		reply(200, okSSE("end_turn")))
	if len(recs) != 2 {
		t.Fatalf("attempt records = %d, want 2:\n%s", len(recs), logs)
	}
	for i, rec := range recs {
		if field(rec, "account_id") != "acct-synthetic" || field(rec, "route_generation") != float64(5) ||
			field(rec, "config_revision") != "77" || field(rec, "owner_attempt") != float64(1) {
			t.Fatalf("attempt %d fields = %v; want binding and revision on every attempt", i+1, rec["fields"])
		}
	}
	if recs[0]["outcome"] != "superseded" || recs[1]["outcome"] != "completed" {
		t.Fatalf("outcomes = %v, %v", recs[0]["outcome"], recs[1]["outcome"])
	}
}
