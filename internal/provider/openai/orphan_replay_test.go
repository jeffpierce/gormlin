package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A crash mid-tool leaves a call with no result. Replay closes it with the
// interruption notice, and the OpenAI Responses encoding carries the pairing.
func TestOrphanedToolCallEncodesWithInterruptionResult(t *testing.T) {
	call := seam.ToolCall{ID: "call_orphan", Name: "browser", Arguments: json.RawMessage(`{"action":"scroll"}`)}
	response := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}
	entries := []seam.TranscriptEntry{{Input: seam.TextContent("scroll the page"), Response: &response}}
	closed, repair := seam.CloseOrphanedToolCalls(entries)
	if repair.Closed != 1 || len(repair.Tools) != 1 || repair.Tools[0] != "browser" {
		t.Fatalf("repair = %+v", repair)
	}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "gpt-6-luna"},
		History: seam.Transcript{Entries: closed}}
	req.Command.Input = seam.TextContent("continue")
	chat, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeResponsesRequest(chat)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var sawCall, sawOutput bool
	for _, item := range body.Input {
		switch item["type"] {
		case "function_call":
			sawCall = true
		case "function_call_output":
			sawOutput = item["call_id"] == "call_orphan" && strings.Contains(item["output"].(string), "interrupted")
		}
	}
	if !sawCall || !sawOutput {
		t.Fatalf("orphaned call not closed: %s", raw)
	}
	// Unclosed history is refused by name, not as a generic failure.
	if _, _, err := encodeRequest(seam.DispatchRequest{Binding: req.Binding, Command: req.Command,
		History: seam.Transcript{Entries: entries}}, nil); err == nil || !strings.Contains(err.Error(), "tool_call_without_result") {
		t.Fatalf("expected named refusal, got %v", err)
	}
}
