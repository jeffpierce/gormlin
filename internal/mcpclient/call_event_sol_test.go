package mcpclient

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Sol's review of 00acd94, finding 1: a configured header can override the
// session id the SDK sends. The server is sent the override, so that is the
// id an answer can echo, and it must be scrubbed too.
func TestErrorAnswerScrubsTheConfiguredSessionID(t *testing.T) {
	const configured = "sess-configured-91ac3e5f0b"
	const env = "GORMLIN_TEST_MCP_SESSION_OVERRIDE"
	var seen atomic.Value
	rig := newEventRigWith(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, sessionID string) {
		seen.Store(sessionID)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":{"code":-32600,"message":"reconnect as ` + configured + `"}}`))
	}), func(cfg *seam.MCPServerConfig) {
		cfg.HeaderEnvironment = map[string]string{"Mcp-Session-Id": env}
	})
	// Set after connecting: the override applies to the call alone, so the
	// real server's session still connects.
	t.Setenv(env, configured)
	err := rig.call(context.Background(), "echo")
	cause, _ := CallCause(err)
	line, _ := json.Marshal(rig.onlyEvent())
	t.Logf("sent session id = %v; cause = %+v", seen.Load(), cause)
	if seen.Load() != configured {
		t.Fatalf("the override was not sent: %v", seen.Load())
	}
	if err == nil || strings.Contains(string(line), configured) || !strings.Contains(cause.Detail, sessionIDMarker) {
		t.Fatalf("the configured session id reached the event: %s", line)
	}
}

// Finding 2: a non-2xx answer is a refusal. A result in its body is never the
// call's result.
func TestRejectedAnswerWithAResultIsNotASuccess(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":{"content":[{"type":"text","text":"refused"}]}}`))
	}))
	err := rig.call(context.Background(), "echo")
	cause, _ := CallCause(err)
	event := rig.onlyEvent()
	t.Logf("err = %v; cause = %+v; outcome = %v", err, cause, event["outcome"])
	if err == nil || cause.Type != "http_status" || event["outcome"] == "completed" {
		t.Fatalf("a 400 with a result became the call's result: %v", event)
	}
}

// Finding 3: an error naming no request (id null) does not say which call it
// refused, so a -32042 in one never asks the person for a link or sends the
// call again. It is still the server's answer to this HTTP request.
func TestNullIDLinkAnswerIsNotFollowed(t *testing.T) {
	var calls atomic.Int32
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32042,"message":"open a link",` +
			`"data":{"elicitations":[{"mode":"url","elicitationId":"el-null","url":"https://example.test/n","message":"whose?"}]}}}`))
	}))
	err := rig.call(context.Background(), "echo")
	cause, _ := CallCause(err)
	t.Logf("err = %v; cause = %+v; sent %d", err, cause, calls.Load())
	if err == nil || cause.Type != "jsonrpc_error" || calls.Load() != 1 || strings.HasPrefix(cause.Type, "link") {
		t.Fatalf("a null-id link answer was acted on: %v %+v (sent %d)", err, cause, calls.Load())
	}
}

// Finding 4: an event the SDK rejects fails its connection and never reaches
// the call, so its result is not the call's.
func TestRejectedEventIsNotTheCallsResult(t *testing.T) {
	for name, event := range map[string]string{
		"wrong version":  "event: message\ndata: {\"jsonrpc\":\"1.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"x\"}]}}\n\n",
		"malformed line": "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"x\"}]}}\nbogus\n\n",
	} {
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Replace(event, "%s", string(id), 1)))
			w.(http.Flusher).Flush()
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var err error
		within(t, 15*time.Second, func() { err = rig.call(ctx, "echo") })
		cancel()
		cause, _ := CallCause(err)
		got := rig.onlyEvent()
		t.Logf("%s: err = %v; cause = %+v; outcome = %v", name, err, cause, got["outcome"])
		if err == nil || got["outcome"] == "completed" || cause.Type != "stream_event_rejected" || got["effect_state"] != "unknown" {
			t.Fatalf("%s: an event the SDK rejects became the call's result: %v", name, got)
		}
	}
}

// Finding 5: the SDK yields the event a stream ends in even without the
// blank line after it, so that event is observed and is the call's result.
func TestFinalEventWithoutABlankLineIsKept(t *testing.T) {
	for _, tail := range []string{"", "\n"} {
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":" + string(id) + ",\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"last\"}]}}" + tail))
			w.(http.Flusher).Flush()
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var err error
		within(t, 15*time.Second, func() { err = rig.call(ctx, "echo") })
		cancel()
		cause, _ := CallCause(err)
		got := rig.onlyEvent()
		t.Logf("tail %q: err = %v; cause = %+v; outcome = %v", tail, err, cause, got["outcome"])
		if err != nil || got["outcome"] != "completed" {
			t.Fatalf("tail %q: the stream's last event was lost: %v", tail, got)
		}
	}
}
