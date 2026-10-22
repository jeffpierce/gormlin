package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalResumeJoinedInputDoesNotReactivateGoalPausedBeforeAdmission(t *testing.T) {
	job := &dispatchJob{op: &opState{goalControlEvents: []seam.GoalControlEvent{{
		Kind: seam.GoalControlResumed, GoalID: "goal", GoalRevision: 3,
		DecisionID: "resume-before-pause", InboxItemIDs: []seam.OpaqueID{"ordinary-human-input"},
	}}}}
	job.cmd.InboxBatch = []seam.InboxItem{{ItemID: "ordinary-human-input", Origin: "operator", Content: seam.TextContent("keep this ordinary message")}}
	a := &Authority{}
	if err := a.retainGoalControlAdmissions(context.Background(), job, seam.GoalExecutionCaptureReply{Reason: "explicit_goal_not_active_for_this_conversation"}); err != nil {
		t.Fatal(err)
	}
	if len(job.op.goalControlEvents) != 0 || len(job.cmd.InboxBatch) != 1 || job.cmd.InboxBatch[0].Content.Blocks[0].Text != "keep this ordinary message" {
		t.Fatal("superseded Resume retained current authority or changed ordinary inbox content")
	}
}

func TestToolRoundMergesOnlyAcceptedInboxControlEventsOnce(t *testing.T) {
	reader := &goalControlReaderStub{events: []seam.GoalControlEvent{{
		Kind: seam.GoalControlResumed, GoalID: "goal", GoalRevision: 3, DecisionID: "resume-decision",
		InboxItemIDs: []seam.OpaqueID{"operator-item", "later-child-item"},
	}}}
	a, job := toolRoundControlFixture(reader)
	job.op.goalExecution = &seam.GoalExecutionSnapshot{GoalID: "goal", GoalRevision: 1}
	item := acceptedToolRoundItem("operator-item", "conversation", job.op.operationID)

	a.mergeToolRoundGoalControlEvents(context.Background(), job, []seam.InboxItem{item})
	a.mergeToolRoundGoalControlEvents(context.Background(), job, []seam.InboxItem{item})
	if len(reader.calls) != 2 || len(reader.calls[0]) != 1 || reader.calls[0][0] != item.ItemID {
		t.Fatalf("reader calls = %#v, want only the exact accepted item on each boundary read", reader.calls)
	}
	if len(job.op.goalControlEvents) != 1 || job.op.goalControlEvents[0].DecisionID != "resume-decision" ||
		len(job.op.goalControlEvents[0].InboxItemIDs) != 2 || job.op.goalControlEvents[0].InboxItemIDs[1] != "later-child-item" {
		t.Fatalf("merged events = %#v, want one canonical event with its full exact source list", job.op.goalControlEvents)
	}
	if job.op.goalExecution.GoalRevision != 1 || len(job.cmd.InboxBatch) != 0 {
		t.Fatal("tool-round metadata changed the immutable goal snapshot or initial inbox batch")
	}
}

func TestToolRoundControlReadFailureDoesNotBlockInboxOrDropExistingMetadata(t *testing.T) {
	reader := &goalControlReaderStub{err: errors.New("read unavailable")}
	a, job := toolRoundControlFixture(reader)
	existing := seam.GoalControlEvent{Kind: seam.GoalControlCreated, GoalID: "goal", DecisionID: "existing"}
	job.op.goalControlEvents = []seam.GoalControlEvent{existing}
	item := acceptedToolRoundItem("operator-item", "conversation", job.op.operationID)

	a.mergeToolRoundGoalControlEvents(context.Background(), job, []seam.InboxItem{item})
	if len(job.op.goalControlEvents) != 1 || job.op.goalControlEvents[0].DecisionID != "existing" {
		t.Fatalf("existing metadata changed after unavailable read: %#v", job.op.goalControlEvents)
	}
	if len(reader.calls) != 1 || len(job.cmd.InboxBatch) != 0 {
		t.Fatal("read failure blocked or rewrote the accepted inbox path")
	}
}

func TestToolRoundSkipsItemsOutsideAcceptedConversationAndOperation(t *testing.T) {
	reader := &goalControlReaderStub{}
	a, job := toolRoundControlFixture(reader)
	wrong := acceptedToolRoundItem("other-item", "other-conversation", job.op.operationID)
	a.mergeToolRoundGoalControlEvents(context.Background(), job, []seam.InboxItem{wrong})
	if len(reader.calls) != 0 || len(job.op.goalControlEvents) != 0 {
		t.Fatal("out-of-scope tool-round item reached the canonical event reader")
	}
}

type goalControlReaderStub struct {
	seam.GoalContinuationAuthority
	events []seam.GoalControlEvent
	err    error
	calls  [][]seam.OpaqueID
}

func (s *goalControlReaderStub) GoalControlEventsForInboxItems(_ context.Context, ids []seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	s.calls = append(s.calls, append([]seam.OpaqueID(nil), ids...))
	return s.events, s.err
}

func (*goalControlReaderStub) GoalControlEventsForOperation(context.Context, seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	return nil, nil
}

func (*goalControlReaderStub) GoalControlEventsForOperations(context.Context, []seam.OpaqueID) (map[seam.OpaqueID][]seam.GoalControlEvent, error) {
	return nil, nil
}

func toolRoundControlFixture(reader *goalControlReaderStub) (*Authority, *dispatchJob) {
	const operation, conversation, standing, principal = "operation", "conversation", "agent:prime:main", "principal"
	a := &Authority{goalContinuations: reader, log: slog.New(slog.NewTextHandler(io.Discard, nil)), mu: sync.Mutex{}}
	a.live = &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{
		operation: {target: seam.LiveControlTarget{OperationID: operation, PrincipalID: principal,
			Conversation: seam.ConversationCoordinate{ConversationID: conversation, StandingAgentID: standing}}},
	}}
	job := &dispatchJob{op: &opState{operationID: operation, traceID: "trace"}, cmd: seam.SendCommand{
		ConversationID: conversation, StandingAgentID: standing,
		Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{
			Endpoint: seam.SurfaceEndpoint{PrincipalID: principal}, ConversationID: conversation}},
	}}
	return a, job
}

func acceptedToolRoundItem(id, conversation string, operation seam.OpaqueID) seam.InboxItem {
	return seam.InboxItem{ItemID: seam.OpaqueID(id), ConversationID: seam.OpaqueID(conversation),
		OperationID: operation, Boundary: "tool_round", State: "preparing"}
}
