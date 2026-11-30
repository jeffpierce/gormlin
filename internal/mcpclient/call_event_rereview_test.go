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

	"github.com/jeffpierce/gormlin/internal/askuser"
)

// Re-review of 73c25db: the server answered round 1 with a question, so the
// call reached it; when round 2 then fails to dial, the event said effect none
// and safe_after_backoff, as if nothing had run. Here the server goes away
// while the question is open, and the person's answer cannot be sent.
func TestLaterRoundFailureKeepsEarlierRoundEvidence(t *testing.T) {
	rig, questions := newAskingEventRig(t, false)
	done := make(chan error, 1)
	ctx := callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", "")
	go func() { _, err := rig.manager.Call(ctx, "fixture", "profile", nil); done <- err }()
	deadline := time.Now().Add(10 * time.Second)
	for len(questions.Pending()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	pending := questions.Pending()
	if len(pending) == 0 {
		t.Fatal("the server's question never reached the card")
	}
	_ = rig.server.Listener.Close()
	rig.server.CloseClientConnections()
	if _, err := questions.Answer(askuser.Answer{QuestionID: pending[0].ID, CommandID: "decline", Outcome: askuser.OutcomeDeclined}); err != nil {
		t.Fatalf("answer: %v", err)
	}
	var err error
	select {
	case err = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the call did not end")
	}
	cause, _ := CallCause(err)
	event := rig.onlyEvent()
	t.Logf("cause = %+v; effect=%v level=%v fields=%v", cause, event["effect_state"], event["level"], group(event, "fields"))
	if cause.Type != "dial_refused" && cause.Type != "transport_closed" {
		t.Fatalf("round 2 should fail on the transport: %v %+v", err, cause)
	}
	if event["effect_state"] != "unknown" || group(event, "cause")["retryability"] == "safe_after_backoff" {
		t.Fatalf("a failure after an answered round claims nothing ran: %v", event)
	}
	if got := group(event, "fields")["earlier_rounds_answered"]; got != float64(1) {
		t.Fatalf("earlier_rounds_answered = %v", got)
	}
}

// Re-review of 73c25db: a wrong-id answer's ids were clipped to 64 bytes
// before the session id was scrubbed, so a clipped id no longer matched and a
// piece of it stayed. The server here echoes its session id inside the id it
// answers with, and in the error message.
func TestMismatchedAnswerScrubsTheSessionIDBeforeClipping(t *testing.T) {
	var sid string
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, sessionID string) {
		sid = sessionID
		id, _ := json.Marshal(strings.Repeat("x", 50) + sessionID)
		answerJSON(w, `{"jsonrpc":"2.0","id":`+string(id)+`,"error":{"code":-32603,"message":"wrong session `+sessionID+`"}}`)
	}))
	err := rig.call(context.Background(), "echo")
	if len(sid) < 12 {
		t.Fatalf("the rig's session id is too short to test: %q", sid)
	}
	cause, ok := CallCause(err)
	if !ok || cause.Type != "jsonrpc_id_mismatch" {
		t.Fatalf("error = %v, cause = %+v", err, cause)
	}
	rig.onlyEvent()
	rig.log.mu.Lock()
	record := rig.log.buf.String()
	rig.log.mu.Unlock()
	noFragment(t, "unit.end record", record, sid)
	noFragment(t, "CallCause", cause.Detail+strings.Join(cause.Chain, " "), sid)
	noFragment(t, "returned error", err.Error(), sid)
}

// Re-review of 73c25db: a non-2xx answer's body was matched by the id it
// names, so a 4xx naming another call's request was kept as that call's
// answer and cleared its place: when its real result came, it was not
// correlated. Call A waits on the server while call B gets a 400 whose body
// names A's request. It is a 400: the SDK does not read the body of a 500,
// 502, 503, 504 or 429.
func TestStatusAnswerDoesNotTakeAnotherCallsPlace(t *testing.T) {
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
			return false // the real server answers call A, once released
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest) // not 5xx or 429: the SDK reads this body
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(first) + `,"error":{"code":-32603,"message":"not yours"}}`))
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
	close(rig.release)
	var errA error
	select {
	case errA = <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("call A did not end")
	}
	if errA != nil {
		cause, _ := CallCause(errA)
		t.Fatalf("call A lost its result to call B's 400: %v %+v", errA, cause)
	}
	causeB, _ := CallCause(errB)
	if errB == nil || causeB.Type != "http_status" {
		t.Fatalf("call B = %v, cause %+v", errB, causeB)
	}
}

// Re-review of 73c25db: a response stream that ends cleanly before its
// response is an incomplete reply, but its io.EOF was set aside and the cause
// fell back to the SDK's error. The server here opens the stream, sends a
// progress notice, and ends it.
func TestIncompleteEventStreamKeepsTypedEOF(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progressToken\":\"p\",\"progress\":1}}\n\n"))
		w.(http.Flusher).Flush()
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var err error
	within(t, 15*time.Second, func() { err = rig.call(ctx, "echo") })
	cause, _ := CallCause(err)
	event := rig.onlyEvent()
	t.Logf("error = %v; cause = %+v; effect = %v", err, cause, event["effect_state"])
	if cause.Type != "transport_eof" || cause.Phase != "stream" || event["effect_state"] != "unknown" {
		t.Fatalf("an incomplete stream is not typed as one: %v", event)
	}
}
