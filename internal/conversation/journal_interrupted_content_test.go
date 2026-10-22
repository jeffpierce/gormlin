package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInterruptedSettlementCommitsRetainedWorkOnce(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	cmd, stamp := f.begin(t, "crashed-op", "crashed-command", "crashed-message", seam.TextContent("accepted before crash"))
	f.store.SetCurrentEndpoint(f.attachment.Endpoint)
	f.store.SetDispatchActivityReader(fixedDispatchActivity{active: false})
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO provider_attempts(operation_id,conversation_id,accepted_head,decision_json,session_json,state,created_at)
		VALUES(?,?,?,'{}','{}','pending',?)`, cmd.OperationID, cmd.ConversationID, cmd.ConversationHeadID, stamp); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	appendEvent := func(sequence int64, event seam.StreamEvent) {
		event.Envelope = seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: cmd.OperationID, CreatedAt: stamp}
		event.Sequence = sequence
		f.append(t, cmd, stamp, string(seam.NewOpaqueID()), seam.SchemaStreamEvent, event)
	}
	text := seam.TextContent("retained partial text")
	appendEvent(0, seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &text})
	call := seam.ToolCall{ID: "completed-call", Name: "screenshot", Arguments: json.RawMessage(`{}`)}
	appendEvent(1, seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: call.ID, Name: call.Name},
		Delta:     &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}})
	toolResult := seam.ToolResult{ToolCallID: call.ID, Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockImage, URI: "gormlin-artifact://retained-image", MediaType: "image/png", Size: 500},
	}}}
	appendEvent(2, seam.StreamEvent{EventType: seam.StreamToolCompleted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: call.ID, Result: &toolResult},
		Delta:     &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &toolResult}}}})
	unknownCall := seam.ToolCall{ID: "unfinished-call", Name: "lookup", Arguments: json.RawMessage(`{}`)}
	appendEvent(3, seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: unknownCall.ID, Name: unknownCall.Name},
		Delta:     &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &unknownCall}}}})
	for range 2 {
		if settled, err := f.store.healActiveDispatch(ctx, string(cmd.OperationID)); err != nil || !settled {
			t.Fatalf("settlement=%v err=%v", settled, err)
		}
	}
	transcript, err := f.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if transcript.Conversation.Generation != f.route.Generation+1 || len(transcript.Entries) != 1 {
		t.Fatalf("repeated settlement did not retain exactly one advanced pair: %+v", transcript.Conversation)
	}
	entry := transcript.Entries[0]
	if entry.Input.Blocks[0].Text != "accepted before crash" || entry.Response == nil {
		t.Fatal("accepted input or retained response missing")
	}
	blocks := entry.Response.Blocks
	if len(blocks) != 6 || blocks[0].Text != "retained partial text" ||
		blocks[2].ToolResult.Content.Blocks[0].URI != "gormlin-artifact://retained-image" ||
		blocks[4].ToolResult.ToolCallID != unknownCall.ID || !blocks[4].ToolResult.IsError ||
		!strings.Contains(blocks[5].Text, "request will not be replayed") {
		t.Fatalf("retained partial/tool/uncertainty content incorrect: %+v", blocks)
	}
	page, err := f.store.ReadFrames(ctx, f.attachment, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var result seam.Result
	for _, frame := range page.Frames {
		if frame.EventKey == "result" {
			if err := json.Unmarshal(frame.Payload, &result); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !result.PartialCommitted || result.Outcome != seam.OutcomeUncertain ||
		result.ConversationGeneration != f.route.Generation+1 || result.Error == nil {
		t.Fatalf("terminal result not joined to the advanced partial head: %+v", result)
	}
}
