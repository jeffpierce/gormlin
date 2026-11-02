package bridge

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The page parser always receives canonical content, including failed calls.
// Error classification accompanies that content rather than replacing it.
// Provider item objects and legacy Data must not override canonical parts.
func TestCanonicalToolPageContract(t *testing.T) {
	call := seam.ToolCall{ID: "native-item", Name: "native.command_execution", Arguments: json.RawMessage(`{"command":"observed"}`)}
	start := seam.StreamEvent{EventType: seam.StreamToolStarted, Delta: &seam.Content{Blocks: []seam.ContentBlock{{
		Type: seam.ContentBlockToolUse, ToolCall: &call, Data: json.RawMessage(`{"id":"wrong"}`),
	}}}}
	got := flatDelta(start)
	if got == nil || got.ToolCallID == nil || *got.ToolCallID != "native-item" || got.Name == nil || *got.Name != call.Name {
		t.Fatalf("canonical call not projected: %#v", got)
	}
	for _, failed := range []bool{false, true} {
		duration := int64(17)
		result := seam.ToolResult{ToolCallID: call.ID, Content: seam.TextContent("observed output\nexitCode=7"), IsError: failed, DurationMS: &duration}
		event := seam.StreamEvent{EventType: seam.StreamToolCompleted, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}}
		raw, err := json.Marshal(flatDelta(event))
		if err != nil {
			t.Fatal(err)
		}
		var page map[string]any
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		_, hasResult := page["result"]
		_, hasError := page["error"]
		if hasResult == hasError || hasError != failed || page["is_error"] != failed || page["duration_ms"] != float64(17) {
			t.Fatalf("tool content or error classification lost: %s", raw)
		}
		content := page["result"]
		if failed {
			content = page["error"].(map[string]any)["content"]
		}
		blocks := content.(map[string]any)["blocks"].([]any)
		if len(blocks) != 1 || blocks[0].(map[string]any)["text"] != "observed output\nexitCode=7" {
			t.Fatalf("canonical result content lost: %s", raw)
		}
		if failed && page["error"].(map[string]any)["message"] != "observed output\nexitCode=7" {
			t.Fatalf("observed error detail lost: %s", raw)
		}
	}
}
