package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logTerminalAttempt writes the "message: provider HTTP attempt" receipt for
// err exactly as the retry loop does for a terminal attempt, and returns the
// decoded record.
func logTerminalAttempt(t *testing.T, err error) map[string]any {
	t.Helper()
	var logs bytes.Buffer
	a := &Authority{log: slog.New(slog.NewJSONHandler(&logs, nil))}
	job := &dispatchJob{op: &opState{operationID: "op-1", traceID: "trace-1", configRevision: seam.ConfigRevisionInt(2)}}
	decision, cause := retryDecision(seam.DispatchOutcome{}, err, provider.HTTPRetryFailure{}, false, 1, 0)
	a.logHTTPAttempt(job, seam.BindingCoordinate{RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER"},
		seam.DispatchOutcome{}, provider.HTTPRetryFailure{}, false, 1, 0, 0, decision, cause, 0, err)
	var record map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var decoded map[string]any
		if json.Unmarshal([]byte(line), &decoded) != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if decoded["msg"] == "message: provider HTTP attempt" {
			record = decoded
		}
	}
	if record == nil {
		t.Fatalf("no provider HTTP attempt receipt in %q", logs.String())
	}
	return record
}

// gormlin_bugs:340: the receipt named only the error type ("*fmt.wrapError"),
// so the reason the turn ended was lost. The wrapped message is now recorded
// beside the type name the receipt already carried.
func TestTerminalAttemptLogsWrappedCauseMessage(t *testing.T) {
	inner := errors.New("codex: provider completed with 1 MCP request(s) lacking a current-turn native intent")
	err := fmt.Errorf("codex: host_mcp_intent_unjoined: %w", inner)
	record := logTerminalAttempt(t, err)
	if record["decision"] != "terminal" || record["cause"] != "*fmt.wrapError" {
		t.Fatalf("decision=%v cause=%v; want the unchanged terminal type name", record["decision"], record["cause"])
	}
	message, _ := record["cause_message"].(string)
	if message != err.Error() {
		t.Fatalf("cause_message = %q; want the whole error message %q", message, err.Error())
	}
	if !strings.Contains(message, "host_mcp_intent_unjoined") || !strings.Contains(message, "lacking a current-turn native intent") {
		t.Fatalf("cause_message = %q; want the wrapped reason", message)
	}
	if record["cause_message_bytes"] != float64(len(err.Error())) || record["cause_message_truncated"] != false {
		t.Fatalf("bytes=%v truncated=%v; want %d and false", record["cause_message_bytes"], record["cause_message_truncated"], len(err.Error()))
	}
	if _, extra := record["cause_chain"]; extra {
		t.Fatalf("cause_chain = %v; want none for an untyped wrap", record["cause_chain"])
	}
}

func TestTerminalAttemptBoundsCauseMessage(t *testing.T) {
	long := strings.Repeat("a", maxDispatchCauseLogBytes) + "é" + strings.Repeat("b", 200)
	record := logTerminalAttempt(t, errors.New(long))
	message, _ := record["cause_message"].(string)
	if record["cause_message_truncated"] != true || record["cause_message_bytes"] != float64(len(long)) {
		t.Fatalf("bytes=%v truncated=%v; want %d and true", record["cause_message_bytes"], record["cause_message_truncated"], len(long))
	}
	if !utf8.ValidString(message) || !strings.HasSuffix(message, policyCauseEllipsis) {
		t.Fatalf("cause_message = %q; want valid UTF-8 cut on a rune boundary", message)
	}
	if len(message) > maxDispatchCauseLogBytes+len(policyCauseEllipsis) {
		t.Fatalf("cause_message = %d bytes; want at most %d plus the marker", len(message), maxDispatchCauseLogBytes)
	}
	if strings.Contains(message, "b") {
		t.Fatalf("cause_message = %q; want nothing past the cut", message)
	}
}

func TestTerminalAttemptRedactsCredentialShapedCauseMessage(t *testing.T) {
	const token = "abcDEF0123456789.token-signature"
	err := errors.New("POST failed: Authorization: Bearer " + token + " api_key=AIzaSyD-ExampleExampleExampleExample1 sk-proj-abcdefghijklmnopqrstuvwxyz0123456789")
	record := logTerminalAttempt(t, err)
	message, _ := record["cause_message"].(string)
	for _, secret := range []string{token, "token-signature", "AIzaSyD-ExampleExampleExampleExample1", "abcdefghijklmnopqrstuvwxyz0123456789"} {
		if strings.Contains(message, secret) {
			t.Fatalf("cause_message kept a credential-shaped value %q: %q", secret, message)
		}
	}
	if !strings.Contains(message, "<redacted>") {
		t.Fatalf("cause_message = %q; want the repo's redaction marker", message)
	}
}

// A wrap must not hide a cause the codebase already classifies: the type name
// "*fmt.wrapError" alone cannot tell a cancellation from a provider refusal.
func TestTerminalAttemptNamesClassifiedCauseInChain(t *testing.T) {
	cancelled := fmt.Errorf("codex: interrupt terminal was not observed: %w", context.Canceled)
	record := logTerminalAttempt(t, cancelled)
	if record["cause"] != "*fmt.wrapError" || record["cause_chain"] != "context_cancelled" {
		t.Fatalf("cause=%v cause_chain=%v; want the wrap plus context_cancelled", record["cause"], record["cause_chain"])
	}

	typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex", Type: "native_turn_terminal_unconfirmed"}}
	record = logTerminalAttempt(t, fmt.Errorf("codex: await turn: %w", typed))
	if record["cause"] != "native_turn_terminal_unconfirmed" || record["cause"] != typedCauseType(typed) {
		t.Fatalf("cause=%v; want the typed cause the receipt already reported", record["cause"])
	}
	if _, extra := record["cause_chain"]; extra {
		t.Fatalf("cause_chain = %v; want none when the type name already names the typed cause", record["cause_chain"])
	}
}

// A successful attempt adds no cause fields, so the receipt stays quiet.
func TestSuccessAttemptCarriesNoCauseMessage(t *testing.T) {
	var logs bytes.Buffer
	a := &Authority{log: slog.New(slog.NewJSONHandler(&logs, nil))}
	job := &dispatchJob{op: &opState{operationID: "op-1", configRevision: seam.ConfigRevisionInt(2)}}
	a.logHTTPAttempt(job, seam.BindingCoordinate{}, seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted},
		provider.HTTPRetryFailure{}, false, 1, time.Second, time.Second, "completed", "provider_response_completed", 0, nil)
	if strings.Contains(logs.String(), "cause_message") {
		t.Fatalf("completed receipt grew cause fields: %s", logs.String())
	}
}
