package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// Sol's review of 2539e27: a server answer whose code is also one the SDK
// uses (-32005, the SDK's "rejected by transport") was read as the SDK's and
// lost. The server's answer is now recognised by what was on the wire, not by
// its code, over both a JSON answer and an event stream.
func TestServerAnswerKeepsItsCodeWhenTheSDKUsesIt(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("event stream %v", stream), func(t *testing.T) {
			rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
				body := `{"jsonrpc":"2.0","id":` + string(id) + `,"error":{"code":-32005,"message":"quota for this tool is spent"}}`
				if !stream {
					answerJSON(w, body)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("event: message\ndata: " + body + "\n\n"))
			}))
			err := rig.call(context.Background(), "echo")
			cause, _ := CallCause(err)
			event := rig.onlyEvent()
			c, fields := group(event, "cause"), group(event, "fields")
			if cause.Type != "jsonrpc_error" || c["source"] != "mcp_server" || fields["jsonrpc_code"] != float64(-32005) {
				t.Fatalf("err = %v, cause = %+v, event = %v", err, cause, event)
			}
			if c["detail"] != "JSON-RPC error -32005: quota for this tool is spent" {
				t.Fatalf("the server's message was lost: %v", c)
			}
		})
	}
}

// A JSON-RPC error with no server answer behind it is not passed off as the
// server's: its source is unattributed and its effect unknown.
func TestJSONRPCErrorWithoutAnAnswerIsUnattributed(t *testing.T) {
	end := classifyCallFailure(context.Background(), wireSnapshot{status: 200}, fmt.Errorf("calling: %w", &jsonrpc.Error{Code: -32603, Message: "made here"}), "")
	if end.cause.Type != "jsonrpc_error_unattributed" || end.cause.Source != "unattributed" || end.effect != seam.EffectUnknown || end.rpcCode != -32603 {
		t.Fatalf("end = %+v", end)
	}
}

// Sol's review of 2539e27: server failures were recorded as no effect (every
// JSON-RPC error) or safe to retry after backoff (5xx, 429). A server that
// failed after the tool began may have done its work. Only codes and statuses
// that say the request was not run claim no effect, and none of them claims a
// retry is safe.
func TestServerFailuresDoNotClaimNoEffectOrSafeRetry(t *testing.T) {
	type want struct {
		effect  seam.EffectState
		outcome seam.UnitOutcome
	}
	cases := map[string]struct {
		end  callEnd
		want want
	}{
		"parse error":      {serverAnswered(rpcAnswer{Code: -32700}, 200), want{seam.EffectNone, seam.UnitOutcomeRefused}},
		"invalid request":  {serverAnswered(rpcAnswer{Code: -32600}, 200), want{seam.EffectNone, seam.UnitOutcomeRefused}},
		"method not found": {serverAnswered(rpcAnswer{Code: -32601}, 200), want{seam.EffectNone, seam.UnitOutcomeRefused}},
		"invalid params":   {serverAnswered(rpcAnswer{Code: -32602}, 200), want{seam.EffectNone, seam.UnitOutcomeRefused}},
		"internal error":   {serverAnswered(rpcAnswer{Code: -32603}, 200), want{seam.EffectUnknown, seam.UnitOutcomeFailed}},
		"server range":     {serverAnswered(rpcAnswer{Code: -32050}, 200), want{seam.EffectUnknown, seam.UnitOutcomeFailed}},
		"application code": {serverAnswered(rpcAnswer{Code: 17}, 200), want{seam.EffectUnknown, seam.UnitOutcomeFailed}},
		"HTTP 500":         {httpStatusEnd(500), want{seam.EffectUnknown, seam.UnitOutcomeFailed}},
		"HTTP 503":         {httpStatusEnd(503), want{seam.EffectUnknown, seam.UnitOutcomeFailed}},
		"HTTP 429":         {httpStatusEnd(429), want{seam.EffectUnknown, seam.UnitOutcomeFailed}},
		"HTTP 400":         {httpStatusEnd(400), want{seam.EffectNone, seam.UnitOutcomeFailed}},
		"HTTP 404":         {httpStatusEnd(404), want{seam.EffectNone, seam.UnitOutcomeFailed}},
	}
	for name, tc := range cases {
		if tc.end.effect != tc.want.effect || tc.end.outcome != tc.want.outcome {
			t.Errorf("%s: effect %s outcome %s, want %s %s", name, tc.end.effect, tc.end.outcome, tc.want.effect, tc.want.outcome)
		}
		if tc.end.cause.Retryability == seam.RetrySafeAfterBackoff {
			t.Errorf("%s: claims a retry is safe after backoff", name)
		}
	}

	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	_ = rig.call(context.Background(), "echo")
	event := rig.onlyEvent()
	if event["effect_state"] != "unknown" || group(event, "cause")["retryability"] == string(seam.RetrySafeAfterBackoff) {
		t.Fatalf("503 event = %v", event)
	}
}
