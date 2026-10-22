package contextplan

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestProjectCompactsChildResultsOnlyInProviderView(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"schema_version": seam.ChildResultInputSchema,
		"observation": map[string]any{
			"result_id": "result-1", "child": map[string]any{"conversation_id": "child-conv"}, "outcome": "completed",
			"response": seam.Content{Blocks: []seam.ContentBlock{
				{Type: seam.ContentBlockReasoning, Text: "private reasoning"},
				{Type: seam.ContentBlockToolUse, Text: "secret tool call"},
				{Type: seam.ContentBlockText, Text: "final child report"},
			}},
			"accepted_input": "private accepted input",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	child := seam.TextContent(string(raw))
	req := seam.DispatchRequest{
		Command:      seam.SendCommand{Input: child, InboxBatch: []seam.InboxItem{{ItemID: "item-1", Origin: "agent", Content: child}}},
		History:      seam.Transcript{Conversation: seam.Conversation{Generation: 1}, Entries: []seam.TranscriptEntry{{Input: child, Response: &child}}},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: child}}},
	}
	projected, err := Project(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	views := []seam.Content{projected.Command.Input, projected.Command.InboxBatch[0].Content,
		projected.History.Entries[0].Input, *projected.History.Entries[0].Response, projected.WorkingTurns.Turns[0].Content}
	for i, view := range views {
		joined := ""
		for _, block := range view.Blocks {
			joined += block.Text
		}
		if strings.Contains(joined, "private reasoning") || strings.Contains(joined, "private accepted input") || !strings.Contains(joined, "final child report") {
			t.Fatalf("provider view %d was not compacted: %#v", i, view)
		}
	}
	if req.Command.Input.Blocks[0].Text != string(raw) || req.History.Entries[0].Input.Blocks[0].Text != string(raw) ||
		req.WorkingTurns.Turns[0].Content.Blocks[0].Text != string(raw) {
		t.Fatal("provider projection mutated accepted input or saved history")
	}
}

func TestProjectPreservesAcceptedAndQueuedInputsAndTrimsCoveredHistory(t *testing.T) {
	accepted := seam.TextContent("accepted")
	queued := seam.TextContent("queued")
	req := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "op-new"}, CommandID: "cmd-new", ConversationID: "conv", Input: accepted, InboxBatch: []seam.InboxItem{{Content: queued}}},
		History:      seam.Transcript{Conversation: seam.Conversation{Generation: 3}, Entries: []seam.TranscriptEntry{{ConversationGeneration: 1, Input: seam.TextContent("old")}, {ConversationGeneration: 3, Input: seam.TextContent("tail")}}},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: accepted}, {Sequence: 2, Role: seam.WorkingTurnUser, Content: queued}}}}
	cp := &seam.ContextCheckpoint{ConversationID: "conv", CoveredGeneration: 1, WorkingOperationID: "op-new", CoveredWorkingSequence: 1, Summary: "prior"}
	got, err := Project(req, cp)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.History.Entries) != 1 || got.History.Entries[0].ConversationGeneration != 3 {
		t.Fatalf("history=%+v", got.History.Entries)
	}
	if got.WorkingTurns == nil || len(got.WorkingTurns.Turns) != 2 || got.WorkingTurns.Turns[0].Sequence != 0 || got.WorkingTurns.Turns[1].Sequence != 2 {
		t.Fatalf("working=%+v", got.WorkingTurns)
	}
	if req.ContextSummary != "" || len(req.History.Entries) != 2 {
		t.Fatal("canonical request was mutated")
	}
}

func TestProjectTrimsMatchingCommittedOperationAfterRestart(t *testing.T) {
	entry := seam.TranscriptEntry{OperationID: "op", ConversationGeneration: 4, Input: seam.TextContent("accepted"), WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Content: seam.TextContent("accepted")}, {Sequence: 1, Content: seam.TextContent("covered")}, {Sequence: 2, Content: seam.TextContent("tail")}}}}
	req := seam.DispatchRequest{Command: seam.SendCommand{ConversationID: "conv"}, History: seam.Transcript{Conversation: seam.Conversation{Generation: 4}, Entries: []seam.TranscriptEntry{entry}}}
	cp := &seam.ContextCheckpoint{ConversationID: "conv", CoveredGeneration: 3, WorkingOperationID: "op", CoveredWorkingSequence: 1, Summary: "recovered"}
	got, err := Project(req, cp)
	if err != nil {
		t.Fatal(err)
	}
	turns := got.History.Entries[0].WorkingTurns.Turns
	if len(turns) != 2 || turns[0].Sequence != 0 || turns[1].Sequence != 2 {
		t.Fatalf("turns=%+v", turns)
	}
}

func TestPrepareRemovesOnlyClosedToolCohortAndQuotesToolData(t *testing.T) {
	seq := seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("keep accepted")},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "call", Name: "read", Arguments: []byte(`{"path":"x"}`)}}}}},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "call", Content: seam.TextContent("result")}}}}},
		{Sequence: 3, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("newest")},
	}}
	_, units := closedCohorts(seq)
	if len(units) < 1 || units[0] != (cohort{1, 3}) {
		t.Fatalf("cohorts=%+v", units)
	}
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("keep accepted")}, WorkingTurns: &seq}
	tail := req
	tail.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{seq.Turns[0], seq.Turns[3]}}
	plan, err := Prepare(req, nil, Estimate(tail))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Request.WorkingTurns.Turns) != 2 || plan.Request.WorkingTurns.Turns[0].Sequence != 0 || plan.Request.WorkingTurns.Turns[1].Sequence != 3 {
		t.Fatalf("tail=%+v", plan.Request.WorkingTurns.Turns)
	}
	if strings.Contains(plan.Source, `"type":"tool_use"`) || !strings.Contains(plan.Source, "quoted_structured_data") {
		t.Fatalf("source contains executable blocks or lost quoted data: %s", plan.Source)
	}
	if plan.EstimatedTokensAfter >= plan.EstimatedTokensBefore {
		t.Fatal("expected reduced provider view")
	}
}

func TestPrepareKeepsDeliveredCorrectionInContiguousSourcePrefix(t *testing.T) {
	seq := seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
		{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("delivered correction"), ControlLinks: []seam.WorkingTurnControlLink{{InboxDeliveryState: "delivered"}}},
		{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "later-call", Name: "read"}}}}},
		{Sequence: 3, Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "later-call", Content: seam.TextContent("result")}}}}},
		{Sequence: 4, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tail")},
	}}
	req := seam.DispatchRequest{WorkingTurns: &seq}
	plan, err := Prepare(req, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if plan.CoveredWorkingSequence != 4 || !strings.Contains(plan.Source, "delivered correction") {
		t.Fatalf("covered=%d source=%s", plan.CoveredWorkingSequence, plan.Source)
	}
	if len(plan.Request.WorkingTurns.Turns) != 1 || plan.Request.WorkingTurns.Turns[0].Sequence != 0 {
		t.Fatalf("tail=%+v", plan.Request.WorkingTurns.Turns)
	}
}

func TestPreparePendingCorrectionStopsContiguousPrefix(t *testing.T) {
	seq := seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("old response")},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("pending correction"), ControlLinks: []seam.WorkingTurnControlLink{{InboxDeliveryState: "preparing"}}},
		{Sequence: 3, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "after-pending", Name: "read"}}}}},
		{Sequence: 4, Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "after-pending"}}}}},
	}}
	plan, err := Prepare(seam.DispatchRequest{WorkingTurns: &seq}, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if plan.CoveredWorkingSequence != 1 || !strings.Contains(plan.Source, "old response") || strings.Contains(plan.Source, "pending correction") {
		t.Fatalf("covered=%d source=%s", plan.CoveredWorkingSequence, plan.Source)
	}
	if len(plan.Request.WorkingTurns.Turns) != 4 || plan.Request.WorkingTurns.Turns[1].Sequence != 2 {
		t.Fatalf("tail=%+v", plan.Request.WorkingTurns.Turns)
	}
}

func TestPrepareSummarizesAllCommittedHistoryAndResetsOldWorkingBoundary(t *testing.T) {
	req := seam.DispatchRequest{
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "new-op"}, Input: seam.TextContent("accepted")},
		History: seam.Transcript{Conversation: seam.Conversation{Generation: 5}, Entries: []seam.TranscriptEntry{
			{ConversationGeneration: 1, Input: seam.TextContent("first")},
			{ConversationGeneration: 3, Input: seam.TextContent("middle")},
			{ConversationGeneration: 5, Input: seam.TextContent("last")},
		}},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
			{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("active tail")},
		}},
	}
	cp := &seam.ContextCheckpoint{ConversationID: "conv", CoveredGeneration: 1, WorkingOperationID: "old-op", CoveredWorkingSequence: 9, Summary: "old summary"}
	tail := req
	tail.ContextSummary = "old summary"
	tail.History.Entries = nil
	plan, err := Prepare(req, cp, Estimate(tail))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Request.History.Entries) != 0 || plan.CoveredGeneration != 5 {
		t.Fatalf("history=%+v covered=%d", plan.Request.History.Entries, plan.CoveredGeneration)
	}
	if plan.CoveredWorkingSequence != 0 || len(plan.Request.WorkingTurns.Turns) != 2 || plan.Request.WorkingTurns.Turns[1].Sequence != 2 {
		t.Fatalf("working boundary=%d turns=%+v", plan.CoveredWorkingSequence, plan.Request.WorkingTurns.Turns)
	}
	for _, text := range []string{"middle", "last"} {
		if !strings.Contains(plan.Source, text) {
			t.Fatalf("source omitted %q: %s", text, plan.Source)
		}
	}
}

func TestPrepareReturnsEmptySourceWhenNoSafeUnitCanBeRemoved(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("accepted")}, WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "pending", Name: "wait"}}}}},
	}}}
	plan, err := Prepare(req, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Source != "" || plan.CoveredWorkingSequence != 0 {
		t.Fatalf("unexpected source/boundary: %q %d", plan.Source, plan.CoveredWorkingSequence)
	}
	if len(plan.Request.WorkingTurns.Turns) != 2 {
		t.Fatal("unresolved tool use was removed")
	}
}

func TestChunksPreservesBytesAndUTF8(t *testing.T) {
	input := strings.Repeat("é", 5) + "x"
	chunks := Chunks(input, 3)
	if strings.Join(chunks, "") != input {
		t.Fatal("chunking changed bytes")
	}
	for _, c := range chunks {
		if !utf8.ValidString(c) {
			t.Fatalf("invalid UTF-8 chunk %q", c)
		}
	}
}
