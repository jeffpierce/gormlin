package message

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func summaryRepeatResult(callID seam.OpaqueID) seam.ContentBlock {
	return seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: callID}}
}

// One operation once saved three summaries in a row, each a summary of the
// last, because the agent asked again after every one. A repeat with nothing
// new is answered with the saved checkpoint; new work makes it summarize again.
func TestRepeatedSummaryRequestIsAnsweredWithSavedCheckpointUntilWorkArrives(t *testing.T) {
	op := &opState{operationID: "op", conversationID: "conversation"}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{"op": op}}
	ctx := context.Background()
	if saved, err := a.RequestSummarizeCompaction(ctx, "op", "call-1"); err != nil || saved != nil || !op.forceContextSummary {
		t.Fatalf("first request: saved=%v err=%v force=%v", saved, err, op.forceContextSummary)
	}
	op.forceContextSummary = false
	a.recordSummaryCheckpoint(op, seam.ContextCheckpoint{ID: "checkpoint-1", ConversationID: "conversation", CreatedByOperationID: "op",
		CreatedAt: time.Now(), CoveredGeneration: 4, WorkingOperationID: "op", CoveredWorkingSequence: 2}, true)
	for _, call := range []string{"call-2", "call-3"} {
		saved, err := a.RequestSummarizeCompaction(ctx, "op", call)
		if err != nil || saved == nil || saved.ID != "checkpoint-1" || saved.CoveredWorkingSequence != 2 || op.forceContextSummary {
			t.Fatalf("repeat %s: saved=%+v err=%v force=%v", call, saved, err, op.forceContextSummary)
		}
		a.noteSummaryRoundWork(op, []seam.ContentBlock{summaryRepeatResult(seam.OpaqueID(call))})
	}
	a.noteSummaryRoundWork(op, []seam.ContentBlock{summaryRepeatResult("read-1")})
	if saved, err := a.RequestSummarizeCompaction(ctx, "op", "call-4"); err != nil || saved != nil || !op.forceContextSummary {
		t.Fatalf("after new work: saved=%v err=%v force=%v", saved, err, op.forceContextSummary)
	}
	op.forceContextSummary = false
	a.recordSummaryCheckpoint(op, seam.ContextCheckpoint{ID: "checkpoint-2", ConversationID: "conversation"}, false)
	if saved, err := a.RequestSummarizeCompaction(ctx, "op", "call-5"); err != nil || saved != nil || !op.forceContextSummary {
		t.Fatalf("after an automatic summary: saved=%v err=%v force=%v", saved, err, op.forceContextSummary)
	}
}
