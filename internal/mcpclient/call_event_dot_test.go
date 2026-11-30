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
)

// Dot's review of 5997f0b, finding 1: the SDK reads a non-2xx body as one
// JSON-RPC message whatever its Content-Type (checkResponse), never as an
// event stream. A result or a -32042 sent as an event in a refused answer
// never reaches the call, so it is neither its result nor a reason to ask for
// a link and send the call again.
func TestRefusedEventStreamIsNotTheCallsAnswer(t *testing.T) {
	for name, data := range map[string]string{
		"result": `"result":{"content":[{"type":"text","text":"refused"}]}`,
		"link": `"error":{"code":-32042,"message":"open a link",` +
			`"data":{"elicitations":[{"mode":"url","elicitationId":"el-sse","url":"https://example.test/s","message":"x"}]}}`,
	} {
		var calls atomic.Int32
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`event: message` + "\n" + `data: {"jsonrpc":"2.0","id":` + string(id) + `,` + data + "}\n\n"))
		}))
		err := rig.call(context.Background(), "echo")
		cause, _ := CallCause(err)
		event := rig.onlyEvent()
		t.Logf("%s: err = %v; cause = %+v; outcome = %v; sent %d", name, err, cause, event["outcome"], calls.Load())
		if err == nil || cause.Type != "http_status" || event["outcome"] == "completed" || calls.Load() != 1 {
			t.Fatalf("%s: an event in a 400 answer counted for the call: %v (sent %d)", name, event, calls.Load())
		}
	}
}

// Finding 2: the SDK counts an event's size over every line it reads for it,
// and fails the connection on one over its limit before reading any of it. So
// an event over the limit is never observed, even when it ends inside the
// same read; one exactly at the limit is the SDK's to read, and is kept.
func TestEventOverTheSDKLimitIsNotObserved(t *testing.T) {
	for _, tc := range []struct {
		name   string
		size   int
		ending string
		want   string
	}{
		{name: "at the limit", size: maxObservedFrame, ending: "\n\n", want: "completed"},
		{name: "one byte over", size: maxObservedFrame + 1, ending: "\n\n", want: "stream_event_rejected"},
		{name: "over, at the end of the stream", size: maxObservedFrame + 1, ending: "\n", want: "stream_event_rejected"},
	} {
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			tail := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":" + string(id) + ",\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"big\"}]}}" + tc.ending
			// A comment line (no field name) pads the event to its size.
			pad := ":" + strings.Repeat("p", tc.size-len(tail)-2) + "\n"
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(pad + tail))
			w.(http.Flusher).Flush()
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		var err error
		within(t, 30*time.Second, func() { err = rig.call(ctx, "echo") })
		cancel()
		cause, _ := CallCause(err)
		got := rig.onlyEvent()
		t.Logf("%s: err = %v; cause = %+v; outcome = %v; effect = %v", tc.name, err, cause, got["outcome"], got["effect_state"])
		if tc.want == "completed" {
			if err != nil || got["outcome"] != "completed" {
				t.Fatalf("%s: an event the SDK reads was lost: %v", tc.name, got)
			}
			continue
		}
		if err == nil || got["outcome"] == "completed" || cause.Type != tc.want || got["effect_state"] != "unknown" {
			t.Fatalf("%s: an event over the SDK's limit became the call's result: %v", tc.name, got)
		}
	}
}

// Finding 3: only a JSON-RPC error the SDK itself decodes refuses the call
// (checkResponse: DecodeMessage, a response with an error). A body naming the
// call's id that is not a valid JSON-RPC response is just a refused HTTP
// request, so no link is asked for and the call is not sent again.
func TestInvalidLinkAnswerIsNotFollowed(t *testing.T) {
	const link = `"error":{"code":-32042,"message":"open a link",` +
		`"data":{"elicitations":[{"mode":"url","elicitationId":"el-bad","url":"https://example.test/b","message":"x"}]}}`
	for name, head := range map[string]string{
		"no version":    `{"id":%s,`,
		"wrong version": `{"jsonrpc":"1.0","id":%s,`,
		"a request":     `{"jsonrpc":"2.0","id":%s,"method":"tools/call",`,
	} {
		var calls atomic.Int32
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(strings.Replace(head, "%s", string(id), 1) + link + "}"))
		}))
		err := rig.call(context.Background(), "echo")
		cause, _ := CallCause(err)
		t.Logf("%s: err = %v; cause = %+v; sent %d", name, err, cause, calls.Load())
		if err == nil || cause.Type != "http_status" || calls.Load() != 1 {
			t.Fatalf("%s: an answer the SDK does not read as an error was acted on: %v %+v (sent %d)", name, err, cause, calls.Load())
		}
	}
}

// Dot's second review (d20c2ee): JSON-RPC forbids a reply with both a result
// and an error, but the SDK decodes one and returns the error. Such a reply
// is the call's failure, typed as malformed: it never asks for a link, never
// sends the call again, and its result is never the call's.
func TestReplyWithResultAndErrorIsMalformed(t *testing.T) {
	const body = `"result":{"content":[{"type":"text","text":"both"}]},"error":{"code":-32042,"message":"open a link",` +
		`"data":{"elicitations":[{"mode":"url","elicitationId":"el-both","url":"https://example.test/m","message":"x"}]}}}`
	for _, tc := range []struct {
		name, contentType string
		status            int
	}{
		{name: "200 json", contentType: "application/json", status: http.StatusOK},
		{name: "400 json", contentType: "application/json", status: http.StatusBadRequest},
		{name: "200 event", contentType: "text/event-stream", status: http.StatusOK},
	} {
		var calls atomic.Int32
		rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
			calls.Add(1)
			reply := `{"jsonrpc":"2.0","id":` + string(id) + `,` + body
			if tc.contentType == "text/event-stream" {
				reply = "event: message\ndata: " + reply + "\n\n"
			}
			w.Header().Set("Content-Type", tc.contentType)
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(reply))
		}))
		err := rig.call(context.Background(), "echo")
		cause, _ := CallCause(err)
		event := rig.onlyEvent()
		t.Logf("%s: err = %v; cause = %+v; outcome = %v; effect = %v; sent %d", tc.name, err, cause, event["outcome"], event["effect_state"], calls.Load())
		if err == nil || cause.Type != "malformed_response" || event["effect_state"] != "unknown" || calls.Load() != 1 {
			t.Fatalf("%s: a reply with a result and an error was acted on: %v (sent %d)", tc.name, event, calls.Load())
		}
	}
}
