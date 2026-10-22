package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeObservedToolsRetainedWithoutDuplicatingHostAssembly(t *testing.T) {
	for _, mode := range []seam.ExecutionMode{seam.ExecutionModeOrdinary, seam.ExecutionModeNativeAgent} {
		_, sink := newTestSink()
		sink.op.binding.ExecutionMode = mode
		before, after := seam.TextContent("before"), seam.TextContent("after")
		call := seam.ToolCall{ID: "provider-item", Name: "native.command_execution"}
		result := seam.ToolResult{ToolCallID: call.ID, Content: seam.TextContent("observed failure"), IsError: true}
		events := []seam.StreamEvent{
			{Sequence: 0, EventType: seam.StreamContentDelta, Delta: &before},
			{Sequence: 1, EventType: seam.StreamToolStarted, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}},
			{Sequence: 2, EventType: seam.StreamToolCompleted, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}},
			{Sequence: 3, EventType: seam.StreamContentDelta, Delta: &after},
		}
		for _, event := range events {
			if err := sink.Emit(event); err != nil {
				t.Fatal(err)
			}
		}
		blocks := sink.drainContent()
		if mode == seam.ExecutionModeNativeAgent {
			if len(blocks) != 4 || blocks[1].ToolCall.ID != call.ID || !blocks[2].ToolResult.IsError || blocks[3].Text != "after" {
				t.Fatalf("native observation order lost: %#v", blocks)
			}
		} else if len(blocks) != 1 || blocks[0].Text != "beforeafter" {
			t.Fatalf("host assembly duplicated: %#v", blocks)
		}
	}
}
