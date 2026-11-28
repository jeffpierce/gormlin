package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Each failure gets its cause typed where it happened. Before this change the
// JSON-RPC error and the closed connection both read "connection_failed"
// (cause.go's text matching), and the server's message was lost.
func TestCallEventTypesEachFailureWhereItHappens(t *testing.T) {
	cases := []struct {
		name, wantType, wantOutcome, wantEffect, wantErr string
		answer                                           intercept
		status, rpcCode                                  float64
	}{
		{name: "server JSON-RPC refusal", wantType: "jsonrpc_error", wantOutcome: "refused", wantEffect: "none", wantErr: "MCP call failed: jsonrpc_error", rpcCode: -32602,
			answer: onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
				answerJSON(w, `{"jsonrpc":"2.0","id":`+string(id)+`,"error":{"code":-32602,"message":"unknown argument colour"}}`)
			})},
		{name: "server JSON-RPC internal error", wantType: "jsonrpc_error", wantOutcome: "failed", wantEffect: "unknown", wantErr: "MCP call failed: jsonrpc_error", rpcCode: -32603,
			answer: onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
				answerJSON(w, `{"jsonrpc":"2.0","id":`+string(id)+`,"error":{"code":-32603,"message":"database down"}}`)
			})},
		{name: "transport EOF", wantType: "transport_eof", wantOutcome: "failed", wantEffect: "unknown", wantErr: "MCP call failed: transport_eof",
			answer: onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
			})},
		{name: "HTTP 502", wantType: "http_status", wantOutcome: "failed", wantEffect: "unknown", wantErr: "MCP call failed: http_status", status: 502,
			answer: onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) { w.WriteHeader(http.StatusBadGateway) })},
		{name: "auth required", wantType: "auth_required", wantOutcome: "refused", wantEffect: "none", wantErr: authRequiredMessage, status: 401,
			answer: onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) { w.WriteHeader(http.StatusUnauthorized) })},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newEventRig(t, slog.LevelDebug, tc.answer)
			err := rig.call(context.Background(), "echo")
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			cause, ok := CallCause(err)
			if !ok || cause.Type != tc.wantType {
				t.Fatalf("CallCause = %+v, %v; want type %s", cause, ok, tc.wantType)
			}
			event := rig.onlyEvent()
			c, fields := group(event, "cause"), group(event, "fields")
			if c["type"] != tc.wantType || event["outcome"] != tc.wantOutcome || event["effect_state"] != tc.wantEffect {
				t.Fatalf("event = %v", event)
			}
			if tc.status != 0 && fields["http_status"] != tc.status {
				t.Fatalf("http_status = %v, want %v", fields["http_status"], tc.status)
			}
			if tc.rpcCode != 0 && fields["jsonrpc_code"] != tc.rpcCode {
				t.Fatalf("jsonrpc_code = %v, want %v", fields["jsonrpc_code"], tc.rpcCode)
			}
			if c["detail"] == nil || c["detail"] == "" {
				t.Fatalf("cause has no detail: %v", c)
			}
		})
	}
}

// The server is gone. The first call may still reach for the connection the
// client kept alive and find it closed (broken pipe or reset), which was
// typed "unclassified" before; the next one finds nothing listening. Both
// are typed, and neither claims an effect it did not see.
func TestCallEventDialRefused(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, nil)
	rig.server.CloseClientConnections()
	_ = rig.server.Listener.Close()
	first := rig.call(context.Background(), "echo")
	if cause, _ := CallCause(first); cause.Type != "transport_closed" && cause.Type != "dial_refused" {
		t.Fatalf("first call after the server went = %v, cause %+v", first, cause)
	}
	err := rig.call(context.Background(), "echo")
	if err == nil || err.Error() != "MCP call failed: dial_refused" {
		cause, _ := CallCause(err)
		t.Fatalf("error = %v, cause = %+v", err, cause)
	}
	events := rig.callEvents()
	event := events[len(events)-1]
	if group(event, "cause")["type"] != "dial_refused" || event["effect_state"] != "none" || event["operator_actionable"] != true {
		t.Fatalf("event = %v", event)
	}
}

// A JSON answer whose id is not the request's can never be matched; before
// this change the call waited for its whole context (observed: 3s of a 3s
// deadline, then "MCP call stopped").
func TestCallEventMismatchedAnswerIDEndsTheCallAtOnce(t *testing.T) {
	for _, id := range []string{"987654", "null"} {
		t.Run(id, func(t *testing.T) {
			rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
				answerJSON(w, `{"jsonrpc":"2.0","id":`+id+`,"error":{"code":-32603,"message":"not yours"}}`)
			}))
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var err error
			within(t, 5*time.Second, func() { err = rig.call(ctx, "echo") })
			if err == nil || err.Error() != "MCP call failed: jsonrpc_id_mismatch" {
				t.Fatalf("error = %v", err)
			}
			event := rig.onlyEvent()
			if group(event, "cause")["type"] != "jsonrpc_id_mismatch" || event["outcome"] != "failed" {
				t.Fatalf("event = %v", event)
			}
		})
	}
}

func TestCallEventCancelledAndTimedOut(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, nil)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if err := rig.call(ctx, "wait"); err == nil {
		t.Fatal("a stopped call succeeded")
	}
	deadline, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	if err := rig.call(deadline, "wait"); err == nil {
		t.Fatal("a timed-out call succeeded")
	}
	events := rig.callEvents()
	if len(events) != 2 || events[0]["outcome"] != "cancelled" || events[1]["outcome"] != "timeout" {
		t.Fatalf("events = %v", events)
	}
	if events[0]["operator_actionable"] == true {
		t.Fatalf("a person's stop is marked operator-actionable: %v", events[0])
	}
}

// One event for a good call, after the answer, with no start line; at the
// default WARN floor a good call and a routine refusal write nothing.
func TestCallEventOneEventAndFloor(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, nil)
	if err := rig.call(context.Background(), "echo"); err != nil {
		t.Fatal(err)
	}
	event := rig.onlyEvent()
	if event["outcome"] != "completed" || event["effect_state"] != "committed" || event["level"] != "INFO" {
		t.Fatalf("event = %v", event)
	}
	if strings.Contains(rig.log.buf.String(), "tool call started") || strings.Contains(rig.log.buf.String(), "tool call observed") {
		t.Fatal("the replaced call lines are still written")
	}

	quiet := newEventRig(t, slog.LevelWarn, nil)
	if err := quiet.call(context.Background(), "echo"); err != nil {
		t.Fatal(err)
	}
	err := quiet.call(context.Background(), "secret")
	if !errors.Is(err, errHiddenTool) {
		t.Fatalf("hidden tool error = %v, want errHiddenTool through CallFailure", err)
	}
	if events := quiet.callEvents(); len(events) != 0 {
		t.Fatalf("routine ends were written at the WARN floor: %v", events)
	}
	loud := newEventRig(t, slog.LevelWarn, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_ = loud.call(context.Background(), "echo")
	if event := loud.onlyEvent(); event["level"] != "WARN" || event["operator_actionable"] != true {
		t.Fatalf("auth_required at the WARN floor = %v", event)
	}
}
