package ollama

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Captured 2026-11-27 05:23 UTC from Ollama 0.40.16 through the local endpoint
// (POST http://127.0.0.1:11434/api/chat, stream true, model
// minimax-m3.1-flash:cloud, one get_time tool offered, prompt "Call the tool
// get_time with timezone UTC"). Only the created_at/model echo is elided.
//
// Shape that matters: the tool call arrives on an earlier frame (done false)
// and the final frame ends the turn with done_reason "tool_calls", an
// OpenAI-style finish reason, instead of "stop". Before the mapping, every such
// turn failed as unsupported_done_reason.
const (
	minimaxToolCallFrame = `{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_c090008f03674028acab15d3","function":{"index":0,"name":"get_time","arguments":{"timezone":"UTC"}}}]},"done":false}`
	minimaxDoneFrame     = `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"tool_calls","total_duration":1104048160,"prompt_eval_count":441,"prompt_eval_cached_count":128,"eval_count":28}`
)

// The same request without a tool offered ended with done_reason "stop", so
// "tool_calls" is tied to a turn that carries calls, not to the model.
const minimaxPlainDoneFrame = `{"message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop","prompt_eval_count":207,"eval_count":14}`

func newDoneReasonDecoder(textTools *textToolFilter) *decoder {
	return &decoder{req: seam.DispatchRequest{Command: seam.SendCommand{MessageID: "m"}}, sink: &ollamaTestSink{},
		facts: map[string]int64{}, ids: map[seam.OpaqueID]bool{}, textTools: textTools}
}

func chunkAll(t *testing.T, d *decoder, frames ...string) error {
	t.Helper()
	for i, frame := range frames {
		err := d.chunk([]byte(frame))
		if err != nil || d.out.TerminalEventType != "" {
			if i != len(frames)-1 {
				t.Fatalf("frame %d ended the turn early: %v", i, err)
			}
			return err
		}
	}
	return nil
}

// A "tool_calls" final frame with a call received in the turn completes exactly
// like a "stop" turn with calls: the turn is a tool turn, completed, and the
// assistant content the model already sent is kept.
func TestMiniMaxToolCallsDoneReasonCompletesToolTurn(t *testing.T) {
	d := newDoneReasonDecoder(nil)
	if err := chunkAll(t, d, minimaxToolCallFrame, minimaxDoneFrame); err != nil {
		t.Fatalf("chunk() = %v, want a completed tool turn", err)
	}
	if d.out.StopReason != seam.StopReasonToolUse || d.out.TerminalEventType != seam.StreamMessageCompleted {
		t.Fatalf("stop reason %q terminal %q, want tool_use/completed", d.out.StopReason, d.out.TerminalEventType)
	}
	if len(d.out.ToolCalls) != 1 || d.out.ToolCalls[0].Name != "get_time" || string(d.out.ToolCalls[0].Arguments) != `{"timezone":"UTC"}` {
		t.Fatalf("tool calls = %+v", d.out.ToolCalls)
	}
	if d.out.AssistantContent == nil || len(d.out.AssistantContent.Blocks) != 1 || d.out.AssistantContent.Blocks[0].Type != seam.ContentBlockToolUse {
		t.Fatalf("assistant content = %+v, want the tool call kept", d.out.AssistantContent)
	}
}

// The same two frames with text before the call: the text the operator already
// saw is kept on the completed turn.
func TestMiniMaxToolCallsDoneReasonKeepsAssistantText(t *testing.T) {
	d := newDoneReasonDecoder(nil)
	withText := strings.Replace(minimaxToolCallFrame, `"content":""`, `"content":"Checking the clock."`, 1)
	if err := chunkAll(t, d, withText, minimaxDoneFrame); err != nil {
		t.Fatalf("chunk() = %v, want a completed tool turn", err)
	}
	if d.out.StopReason != seam.StopReasonToolUse || d.out.AssistantContent == nil || len(d.out.AssistantContent.Blocks) != 2 {
		t.Fatalf("out = %+v", d.out)
	}
	if text := d.out.AssistantContent.Blocks[0]; text.Type != seam.ContentBlockText || text.Text != "Checking the clock." {
		t.Fatalf("first block = %+v", text)
	}
}

// A text-protocol call lands in the same place, so the same done_reason
// completes the turn.
func TestToolCallsDoneReasonWithTextParsedCall(t *testing.T) {
	filter := newTextToolFilter([]seam.ToolDefinition{{Name: "clock", InputSchema: json.RawMessage(`{"type":"object"}`)}})
	d := newDoneReasonDecoder(filter)
	frame := `{"message":{"role":"assistant","content":"<tool_call>{\"name\":\"clock\",\"arguments\":{}}</tool_call>"},"done":true,"done_reason":"tool_calls"}`
	if err := chunkAll(t, d, frame); err != nil {
		t.Fatalf("chunk() = %v, want a completed tool turn", err)
	}
	if d.out.StopReason != seam.StopReasonToolUse || len(d.out.ToolCalls) != 1 || d.out.ToolCalls[0].Name != "clock" {
		t.Fatalf("out = %+v", d.out)
	}
}

// "tool_calls" with nothing received is a contradiction: a typed failure that
// reaches the WARN line and the cause, never an empty successful turn.
func TestToolCallsDoneReasonWithoutCallsIsRefused(t *testing.T) {
	d := newDoneReasonDecoder(nil)
	err := chunkAll(t, d, `{"message":{"role":"assistant","content":"Done."},"done":true,"done_reason":"tool_calls"}`)
	var response *ResponseError
	if !errors.As(err, &response) || response.Reason != "tool_calls_done_without_calls" {
		t.Fatalf("chunk() = %v, want tool_calls_done_without_calls", err)
	}
	if d.out.TerminalEventType != "" || d.out.StopReason != "" {
		t.Fatalf("a refused turn already completed: %+v", d.out)
	}
	if response.DoneReason != "tool_calls" || response.DoneReasonKind != "string" {
		t.Fatalf("kept done_reason = %q kind %q", response.DoneReason, response.DoneReasonKind)
	}
	cause := response.DispatchCause()
	if cause.Type != "tool_calls_done_without_calls" || !strings.Contains(cause.Message, `done_reason "tool_calls"`) ||
		!strings.Contains(cause.Message, "no tool call") {
		t.Fatalf("cause = %+v", cause)
	}
	var buf bytes.Buffer
	logResponseFailure(slog.New(slog.NewJSONHandler(&buf, nil)), err)
	var record map[string]any
	if unmarshalErr := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record); unmarshalErr != nil {
		t.Fatalf("WARN is not one record: %v: %s", unmarshalErr, buf.String())
	}
	if record["msg"] != "ollama response failed" || record["reason"] != "tool_calls_done_without_calls" ||
		record["done_reason"] != "tool_calls" || record["done_reason_kind"] != "string" ||
		record["done_reason_value_omitted"] != false || record["done_reason_bytes"] != float64(len("tool_calls")) ||
		record["provider_answered"] != true {
		t.Fatalf("WARN fields = %s", buf.String())
	}
	if finishErr := d.finishResponseFailure(err); finishErr == nil ||
		d.out.TerminalEventType != seam.StreamMessageFailed || d.out.StopReason != seam.StopReasonError {
		t.Fatalf("finish = %v terminal %q stop %q, want failed/error", finishErr, d.out.TerminalEventType, d.out.StopReason)
	}
}

// Every other unknown value stays refused, and an accepted value with no calls
// still ends the turn as it did.
func TestDoneReasonMappingElsewhereUnchanged(t *testing.T) {
	cases := []struct {
		name      string
		frames    []string
		wantStop  seam.StopReason
		wantErr   string
		completed bool
	}{
		{name: "vendor value still refused", frames: []string{`{"message":{"role":"assistant","content":"answer"},"done":true,"done_reason":"unload"}`}, wantErr: "unsupported_done_reason"},
		{name: "stop without calls", frames: []string{minimaxPlainDoneFrame}, wantStop: seam.StopReasonEndTurn, completed: true},
		{name: "stop with calls", frames: []string{minimaxToolCallFrame, strings.Replace(minimaxDoneFrame, `"tool_calls"`, `"stop"`, 1)}, wantStop: seam.StopReasonToolUse, completed: true},
		{name: "length without calls", frames: []string{`{"message":{"role":"assistant","content":"partial"},"done":false}`, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"length"}`}, wantStop: seam.StopReasonMaxTokens, completed: true},
		{name: "length with calls", frames: []string{minimaxToolCallFrame, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"length"}`}, wantErr: "truncated_tool_turn"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDoneReasonDecoder(nil)
			err := chunkAll(t, d, c.frames...)
			if c.wantErr != "" {
				var response *ResponseError
				if !errors.As(err, &response) || response.Reason != c.wantErr {
					t.Fatalf("chunk() = %v, want %s", err, c.wantErr)
				}
				return
			}
			if err != nil || d.out.StopReason != c.wantStop {
				t.Fatalf("chunk() = %v stop %q, want %q", err, d.out.StopReason, c.wantStop)
			}
			if c.completed && d.out.TerminalEventType != seam.StreamMessageCompleted {
				t.Fatalf("terminal = %q", d.out.TerminalEventType)
			}
		})
	}
}

// The stream receipt pairs the accepted done_reason with the tool calls the turn
// carried, so a "tool_calls" completion is readable from the log alone.
func TestStreamReceiptRecordsToolCallsReceived(t *testing.T) {
	d := newDoneReasonDecoder(nil)
	d.observation = newStreamObservation()
	if err := chunkAll(t, d, minimaxToolCallFrame, minimaxDoneFrame); err != nil {
		t.Fatalf("chunk() = %v", err)
	}
	var buf bytes.Buffer
	d.observation.log(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), d.out)
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record); err != nil {
		t.Fatalf("receipt is not one record: %v: %s", err, buf.String())
	}
	if record["msg"] != "ollama stream observation" || record["done_reason"] != "tool_calls" ||
		record["mapped_stop_reason"] != string(seam.StopReasonToolUse) || record["tool_calls_received"] != float64(1) {
		t.Fatalf("receipt = %s", buf.String())
	}
}
