package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Senior review of 3eec576, finding 1: a non-2xx answer that names its own
// request may carry a session id the SDK never stored (it checks the header
// only after a 2xx). The server's message names that id with no key before
// it, so only the header the answer carried can scrub it.
func TestErrorAnswerScrubsTheAnswersSessionID(t *testing.T) {
	const rotated = "sess-rotated-4b1f9c2e7d"
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		w.Header().Set("Mcp-Session-Id", rotated)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":{"code":-32600,"message":"reconnect as ` + rotated + `"}}`))
	}))
	err := rig.call(context.Background(), "echo")
	cause, _ := CallCause(err)
	event := rig.onlyEvent()
	line, _ := json.Marshal(event)
	t.Logf("cause = %+v", cause)
	if err == nil || cause.Type != "jsonrpc_error" || strings.Contains(string(line), rotated) || strings.Contains(cause.Detail, rotated) {
		t.Fatalf("the answer's session id reached the event: %s", line)
	}
	if !strings.Contains(cause.Detail, sessionIDMarker) {
		t.Fatalf("detail lost the scrub marker: %q", cause.Detail)
	}
}

// Finding 2: the server accepted the call's POST and opened its event stream,
// the stream broke, and the SDK's resume GET was refused. The POST was
// delivered, so the call's effect is unknown, never none.
func TestRejectedResumeKeepsTheDeliveredCallUnknown(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized} {
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("id: e1\nretry: 10\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progressToken\":\"p\",\"progress\":1}}\n\n"))
			w.(http.Flusher).Flush()
		}))
		var resumes atomic.Int32
		refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			resumes.Add(1)
			w.WriteHeader(status)
		})
		rig.resume.Store(&refuse)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var err error
		within(t, 15*time.Second, func() { err = rig.call(ctx, "echo") })
		cancel()
		cause, _ := CallCause(err)
		event := rig.onlyEvent()
		t.Logf("status %d: resumes = %d, cause = %+v, effect = %v", status, resumes.Load(), cause, event["effect_state"])
		if resumes.Load() == 0 {
			t.Fatalf("status %d: the SDK never resumed the stream", status)
		}
		want := "resume_rejected"
		if status == http.StatusUnauthorized {
			want = "auth_required"
		}
		if err == nil || event["effect_state"] != "unknown" || cause.Type != want {
			t.Fatalf("status %d: a refused resume hid the delivered call: %v", status, event)
		}
	}
}

// Finding 4: the SDK surfaces the JSON-RPC error in any non-2xx body,
// whatever request it names. A 400 to call B carrying call A's -32042 must
// not send the person to A's link or send B again.
func TestLinkRequiredForAnotherRequestIsNotFollowed(t *testing.T) {
	var first json.RawMessage
	seen := make(chan struct{})
	var calls atomic.Int32
	rig := newEventRig(t, slog.LevelDebug, func(w http.ResponseWriter, method string, id json.RawMessage, _ string) bool {
		if method != "tools/call" {
			return false
		}
		if calls.Add(1) == 1 {
			first = append(json.RawMessage(nil), id...)
			close(seen)
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(first) + `,"error":{"code":-32042,"message":"open a link",` +
			`"data":{"elicitations":[{"mode":"url","elicitationId":"el-1","url":"https://example.test/a","message":"for call A"}]}}}`))
		return true
	})
	waited := make(chan error, 1)
	go func() { waited <- rig.call(context.Background(), "wait") }()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("call A never reached the server")
	}
	errB := rig.call(context.Background(), "echo")
	sentB := calls.Load() - 1
	close(rig.release)
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("call A did not end")
	}
	causeB, _ := CallCause(errB)
	t.Logf("call B = %v; cause = %+v; sent %d times", errB, causeB, sentB)
	if errB == nil || causeB.Type != "http_status" || sentB != 1 {
		t.Fatalf("call B acted on call A's link answer: %v %+v (sent %d)", errB, causeB, sentB)
	}
}

// Finding 5: the SDK skips an event named anything but "message". A result
// sent in such an event never reaches the call, so it is not the call's
// result, and the stream that then ends is still an incomplete reply.
func TestSkippedEventTypeIsNotTheCallsResult(t *testing.T) {
	for _, name := range []string{"ping", "Message"} {
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("event: " + name + "\ndata: {\"jsonrpc\":\"2.0\",\"id\":" + string(id) + ",\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"skipped\"}]}}\n\n"))
			w.(http.Flusher).Flush()
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var err error
		within(t, 15*time.Second, func() { err = rig.call(ctx, "echo") })
		cancel()
		cause, _ := CallCause(err)
		event := rig.onlyEvent()
		t.Logf("event %q: err = %v; cause = %+v", name, err, cause)
		if err == nil || cause.Type != "transport_eof" || event["effect_state"] != "unknown" {
			t.Fatalf("event %q: a frame the SDK skips counted for the call: %v", name, event)
		}
	}
}

// PR #12 (tools, 6edb6ac) logs every MCP call error as unknown at WARN unless
// the error says nothing was sent. A call refused before sending says so; a
// delivered call that failed does not.
func TestCallFailureSaysWhetherAnythingWasSent(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	type effectUncertain interface{ EffectUncertain() bool }
	for _, tc := range []struct {
		tool string
		args json.RawMessage
		want bool
	}{
		{tool: "secret", want: false},
		{tool: "", want: false},
		{tool: "echo", args: json.RawMessage(`[1]`), want: false},
		{tool: "echo", want: true},
	} {
		_, err := rig.manager.Call(context.Background(), "fixture", tc.tool, tc.args)
		var mark effectUncertain
		if !errors.As(err, &mark) || mark.EffectUncertain() != tc.want {
			cause, _ := CallCause(err)
			t.Fatalf("tool %q: err = %v, cause %+v, want EffectUncertain %v", tc.tool, err, cause, tc.want)
		}
	}
	if _, err := rig.manager.Call(context.Background(), "nowhere", "echo", nil); err == nil {
		t.Fatal("a call to an unknown server succeeded")
	} else if mark := effectUncertain(nil); !errors.As(err, &mark) || mark.EffectUncertain() {
		t.Fatalf("server_unavailable: %v", err)
	}
}
