package message

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preparation counts the request against the window it budgets, so on a
// 4,096-token window the built-in guide is the short form in the estimate that
// decides compaction, not the whole guide that would read as over the window.
func TestPreparationEstimateCountsGuideForSmallWindow(t *testing.T) {
	estimate := func(window int64) int64 {
		a := &Authority{store: noCheckpointStore{newFakeStore()}, usageStore: struct{ seam.UsageWriter }{}, log: slog.New(slog.NewJSONHandler(&continuationLog{}, nil))}
		cmd := newTestCommand("conversation-1", "head-1", 1)
		job := &dispatchJob{op: &opState{operationID: "op-1"}, cmd: cmd, binding: testBinding(), provider: providerSnapshot{hasMetadata: true}}
		answer := seam.TextContent("an answer")
		req := seam.DispatchRequest{Binding: testBinding(), Command: cmd, RequestSettings: &seam.ModelRequestSettings{ContextWindowTokens: &window},
			History: seam.Transcript{Conversation: seam.Conversation{ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: 1},
				Entries: []seam.TranscriptEntry{{ConversationGeneration: 1, MessageID: "message-1", Input: seam.TextContent("a question"),
					Response: &answer, Outcome: seam.OutcomeCompleted, CreatedAt: time.Now()}}}}
		var budget *seam.DispatchContextBudget
		if _, err := a.prepareHostContext(context.Background(), job, &fakeAdapter{}, req, &budget); err != nil {
			t.Fatalf("prepare at a %d-token window: %v", window, err)
		}
		if budget == nil || budget.WindowTokens != window {
			t.Fatalf("prepared budget %+v, want window %d", budget, window)
		}
		return job.preparedEstimate
	}
	small, large := estimate(4096), estimate(262144)
	if small > 4096/4 || small >= large {
		t.Fatalf("estimate at a 4096 window is %d tokens, at 262144 it is %d; the small one must fit a quarter of its window", small, large)
	}
}