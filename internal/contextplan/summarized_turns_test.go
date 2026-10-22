package contextplan

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPrepareRecordsOnlyNewlySummarizedSourceReferences(t *testing.T) {
	toolID := seam.OpaqueID("tool-call-7")
	req := seam.DispatchRequest{
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "active-op"}, Input: seam.TextContent("current request")},
		History: seam.Transcript{Conversation: seam.Conversation{Generation: 2}, Entries: []seam.TranscriptEntry{{
			ConversationGeneration: 2, MessageID: "message-2", OperationID: "committed-op",
			InboxItems: []seam.InboxItem{{ItemID: "inbox-2"}}, Input: seam.TextContent("old user data"),
			Response: ptrContent(seam.TextContent("old assistant data")),
		}}},
		WorkingTurns: &seam.WorkingTurnSequence{Revision: 4, Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("current request")},
			{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: toolID, Name: "read"}}}}},
			{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: toolID, Content: seam.TextContent("old tool result")}}}}, ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: "inbox-7", InboxDeliveryState: "delivered"}}},
		}},
	}
	plan, err := Prepare(req, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.SummarizedTurns) != 2 {
		t.Fatalf("summarized refs=%+v, want committed entry and working cohort", plan.SummarizedTurns)
	}
	committed := plan.SummarizedTurns[0]
	if committed.Kind != "committed_entry" || committed.ConversationGeneration != 2 || committed.MessageID != "message-2" || committed.OperationID != "committed-op" || len(committed.InboxItemIDs) != 1 || committed.InboxItemIDs[0] != "inbox-2" {
		t.Fatalf("committed reference lost source identity: %+v", committed)
	}
	working := plan.SummarizedTurns[1]
	if working.Kind != "working_turns" || working.OperationID != "active-op" || len(working.WorkingSequences) != 2 || working.WorkingSequences[0] != 1 || working.WorkingSequences[1] != 2 {
		t.Fatalf("working reference lost operation/sequences: %+v", working)
	}
	if len(working.InboxItemIDs) != 1 || working.InboxItemIDs[0] != "inbox-7" || len(working.ToolCallIDs) != 1 || working.ToolCallIDs[0] != toolID {
		t.Fatalf("working reference lost ingress/tool identity: %+v", working)
	}
	if !strings.Contains(plan.Source, "summarized_turns") || !strings.Contains(plan.Source, "message-2") || !strings.Contains(plan.Source, "tool-call-7") {
		t.Fatalf("source digest input does not bind source references: %s", plan.Source)
	}
	if strings.Contains(strings.Join([]string{string(plan.SummarizedTurns[0].MessageID), string(plan.SummarizedTurns[1].OperationID)}, " "), "old user data") {
		t.Fatal("reference metadata unexpectedly contains body text")
	}
}

func ptrContent(content seam.Content) *seam.Content { return &content }
