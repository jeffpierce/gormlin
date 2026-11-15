package message

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A tool result too big to retain in one frame must reach the model as a tool
// error naming the bound and size, not fail the turn at the sink.
func TestOversizeToolResultBecomesNamedToolError(t *testing.T) {
	call := tools.ToolCall{ID: "c1", Name: "fs"}
	big := tools.ToolResult{ToolCallID: "c1", Content: strings.Repeat("x", seam.MaxJournalPayload)}
	got, over := oversizeToolResult(call, big, toolCompletedEvent(0, "m", call, big))
	if !over || !got.IsError || !strings.Contains(got.Content, "8388608") || !strings.Contains(got.Content, "bytes, over") {
		t.Fatalf("oversize = %v, result = %+v", over, got)
	}
	small := tools.ToolResult{ToolCallID: "c1", Content: "ok"}
	if _, over := oversizeToolResult(call, small, toolCompletedEvent(0, "m", call, small)); over {
		t.Fatal("small result flagged oversize")
	}
}
