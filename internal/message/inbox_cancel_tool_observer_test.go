package message

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestInboxObserverInterruptDuringToolKeepsUsableHistory(t *testing.T) {
	entered := make(chan struct{})
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "controlled_cancellable_wait", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		close(entered)
		<-ctx.Done()
		return "", ctx.Err()
	})
	var calls atomic.Int32
	f := newInboxObserver(t, registry, func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			if err := inboxObserverText(sink, "completed text before tool wait"); err != nil {
				return seam.DispatchOutcome{}, err
			}
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{{ID: "cancelled-tool-call", Name: "controlled_cancellable_wait", Arguments: json.RawMessage(`{}`)}}}, nil
		}
		if len(req.History.Entries) != 1 {
			t.Fatalf("next history entries=%d", len(req.History.Entries))
		}
		entry := req.History.Entries[0]
		if !entry.PartialCommitted || entry.Outcome != seam.OutcomeCancelled || entry.WorkingTurns == nil {
			t.Errorf("partial identity not preserved: %+v", entry)
		}
		seenCall, seenResult := false, false
		for _, turn := range entry.WorkingTurns.Turns {
			for _, block := range turn.Content.Blocks {
				if block.ToolCall != nil && block.ToolCall.ID == "cancelled-tool-call" {
					seenCall = true
				}
				if block.ToolResult != nil && block.ToolResult.ToolCallID == "cancelled-tool-call" && block.ToolResult.IsError {
					seenResult = true
				}
			}
		}
		if !seenCall || !seenResult {
			t.Errorf("unusable next tool history: tool_use=%v cancelled_tool_result=%v", seenCall, seenResult)
		}
		return inboxObserverComplete(), inboxObserverText(sink, "correction after cancelled tool")
	})
	f.start(t)
	awaitInboxSignal(t, entered)
	f.submit(t, "tool-interrupt", seam.TextContent("stop that tool and change direction"), true)
	waitTerminal(t, f.done)
	waitTerminal(t, f.done)
	t.Logf("conversation=%s interrupted_tool=cancelled-tool-call completed_text_preserved=true matched_cancelled_tool_result=true provider_dispatches=%d", f.coord.ConversationID, calls.Load())
}
