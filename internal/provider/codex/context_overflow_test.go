package codex

import (
	"encoding/json"
	"log/slog"
	"testing"
)

// The app-server's context-window failure must be recognized in both places
// codex-rs v2 puts it: turn/completed turn.error.codexErrorInfo (string form,
// any casing) and a final "error" notification before a turn/completed that
// carries no codexErrorInfo. Object-form variants of other errors are not it.
func TestCodexContextWindowExceededDecodes(t *testing.T) {
	failed := func(info string) json.RawMessage {
		return json.RawMessage(`{"threadId":"thr","turn":{"id":"turn","items":[],"status":"failed","error":{"message":"m","codexErrorInfo":` + info + `,"additionalDetails":null}}}`)
	}
	for _, tc := range []struct {
		name   string
		params json.RawMessage
		note   turnErrorNote
		want   bool
	}{
		{"turn error string", failed(`"contextWindowExceeded"`), turnErrorNote{}, true},
		{"turn error other casing", failed(`"ContextWindowExceeded"`), turnErrorNote{}, true},
		{"turn error other variant object", failed(`{"httpConnectionFailed":{"httpStatusCode":502}}`), turnErrorNote{}, false},
		{"turn error null info uses final error notification", failed(`null`), turnErrorNote{contextWindowExceeded: true}, true},
		{"completed turn is never an overflow", json.RawMessage(`{"turn":{"status":"completed"}}`), turnErrorNote{contextWindowExceeded: true}, false},
	} {
		status, overflowed, err := decodeTurnCompleted(tc.params, tc.note)
		if err != nil || overflowed != tc.want || status == "" {
			t.Fatalf("%s: status=%q overflowed=%v err=%v", tc.name, status, overflowed, err)
		}
	}
	var note turnErrorNote
	retrying := json.RawMessage(`{"error":{"message":"m","codexErrorInfo":"contextWindowExceeded"},"willRetry":true,"threadId":"thr","turnId":"turn"}`)
	final := json.RawMessage(`{"error":{"message":"m","codexErrorInfo":"contextWindowExceeded"},"willRetry":false,"threadId":"thr","turnId":"turn"}`)
	if !note.observe(slog.Default(), notifyError, retrying) || note.contextWindowExceeded {
		t.Fatalf("a retried error must not mark the turn: %+v", note)
	}
	if !note.observe(slog.Default(), notifyError, final) || !note.contextWindowExceeded {
		t.Fatalf("a final context-window error must mark the turn: %+v", note)
	}
	if note.observe(slog.Default(), notifyTurnStarted, final) {
		t.Fatal("only the error notification is consumed")
	}
}
