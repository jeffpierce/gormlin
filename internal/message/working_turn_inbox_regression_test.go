package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type observedWorkingJournal struct {
	*fakeStore
	appends []seam.WorkingTurnAppend
}

func (s *observedWorkingJournal) AppendWorkingTurns(_ context.Context, request seam.WorkingTurnAppend) (uint64, error) {
	s.appends = append(s.appends, request)
	return request.ExpectedRevision + uint64(len(request.Turns)), nil
}

func TestOrdinaryWorkingTurnCallerDoesNotCreateInboxLinks(t *testing.T) {
	journal := &observedWorkingJournal{fakeStore: newFakeStore()}
	target := seam.LiveControlTarget{OperationID: "operation", UsageAttemptID: "usage"}
	a := &Authority{store: journal, live: &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{
		target.OperationID: {target: target},
	}}}
	job := &dispatchJob{op: &opState{operationID: target.OperationID}, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	working := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: seam.TextContent("original")}}}
	blocks := []seam.ContentBlock{
		seam.TextContent("assistant").Blocks[0],
		{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "tool", Name: "example"}},
		{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "tool", Content: seam.TextContent("result")}},
		seam.TextContent("continued assistant").Blocks[0],
	}
	if err := a.ordinaryRecordRound(context.Background(), job, working, blocks); err != nil {
		t.Fatal(err)
	}
	if len(journal.appends) != 3 || working.Revision != 3 || len(working.Turns) != 4 {
		t.Fatalf("appends=%d revision=%d turns=%d", len(journal.appends), working.Revision, len(working.Turns))
	}
	roles := []seam.WorkingTurnRole{seam.WorkingTurnAssistant, seam.WorkingTurnUser, seam.WorkingTurnAssistant}
	for i, request := range journal.appends {
		if request.ExpectedRevision != uint64(i) || len(request.Turns) != 1 {
			t.Fatalf("append %d: %+v", i, request)
		}
		turn := request.Turns[0]
		if turn.Sequence != uint64(i+1) || turn.Role != roles[i] || turn.SourceUsageAttemptID != target.UsageAttemptID || len(turn.ControlLinks) != 0 {
			t.Fatalf("ordinary append %d: %+v", i, turn)
		}
	}
	if journal.appends[1].Turns[0].Content.Blocks[0].Type != seam.ContentBlockToolResult {
		t.Fatal("tool result was not retained as a user working turn")
	}
}
