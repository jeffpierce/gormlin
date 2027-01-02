package message

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Switching a conversation from a model that carried the full operating guide
// to a 4,096-token runner: the conversation estimate carries the old model's
// 3,802-token request forward beside the 4,096-token target window
// (conversation_estimate/cross_model_estimate). Preparation must count the
// short projected request against the target window (with that window's guide
// form), not report the stale count or compact on it.
func TestPreparationIgnoresCrossModelEstimateForSmallRunner(t *testing.T) {
	oldTokens, target := int64(3802), int64(4096)
	logs := &continuationLog{}
	a := &Authority{store: noCheckpointStore{newFakeStore()}, usageStore: struct{ seam.UsageWriter }{},
		log: slog.New(slog.NewJSONHandler(logs, nil))}
	cmd := newTestCommand("conversation-1", "head-1", 2)
	binding := testBinding()
	binding.VendorModelID = "qwen3-4k-runner"
	job := &dispatchJob{op: &opState{operationID: "op-1", traceID: "trace-1"}, cmd: cmd,
		binding: binding, provider: providerSnapshot{hasMetadata: true}}
	answer := seam.TextContent("an answer")
	req := seam.DispatchRequest{Binding: binding, Command: cmd, History: seam.Transcript{
		Conversation: seam.Conversation{ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: 2},
		Entries: []seam.TranscriptEntry{
			{ConversationGeneration: 1, MessageID: "message-1", Input: seam.TextContent("a question"),
				Response: &answer, Outcome: seam.OutcomeCompleted, CreatedAt: time.Now()},
			{ConversationGeneration: 2, MessageID: "message-2", Input: seam.TextContent("hello"),
				Outcome: seam.OutcomeCompleted, CreatedAt: time.Now()},
		}}}
	projected, _, err := contextplan.ProjectWithCompatibility(req, nil)
	if err != nil {
		t.Fatalf("project request: %v", err)
	}
	job.projectGoalPrompt(&projected)

	policy := contextbudget.FromSettings(nil)
	windowBudget := policy.ForWindow(target)
	observedAt := time.Now().UTC()
	measurement := seam.ContextWindowMeasurement{
		Status:            seam.ContextStatusEstimated,
		Reason:            "cross_model_estimate",
		MeasurementSource: seam.ContextMeasurementConversationEstimate,
		ConversationID:    cmd.ConversationID,
		InputTokens:       &oldTokens,
		WindowTokens:      &target,
		UsableTokens:      &windowBudget.UsableTokens,
		ReserveTokens:     &windowBudget.ReplyReserveTokens,
		AttemptID:         "old-model-attempt",
		ModelID:           binding.VendorModelID,
		ObservedAt:        &observedAt,
		WindowSource:      seam.ContextWindowSourceRouteInventory,
	}

	got, window, _ := a.resolveContextPreparation(context.Background(), job, req, projected, measurement, nil)
	if window != target {
		t.Fatalf("preparation window is %d, want the %d-token target", window, target)
	}
	tools, _ := job.deliveredToolTokens(contextbudget.LimitWindow(target, nil))
	short := contextplan.Estimate(withStandingWindow(projected, contextbudget.LimitWindow(target, nil))) + tools
	decision := a.observedContextSummaryRequired(job, nil, policy, policy.ForWindow(window), got)
	if got.InputTokens == nil {
		t.Fatalf("preparation returned no input count for the short %d-token projected request", short)
	}
	t.Logf("cross-model preparation: reported %d tokens (stale %d), projected request %d tokens, automatic_summary=%v",
		*got.InputTokens, oldTokens, short, decision)
	if *got.InputTokens != short {
		t.Fatalf("cross-model estimate reported %d tokens against a %d-token target for a short projected request (%d tokens); "+
			"the stale %d-token count from the old model must not be reported",
			*got.InputTokens, target, short, oldTokens)
	}
	if decision {
		t.Fatalf("automatic compaction triggered on the stale cross-model count: %+v", got)
	}
}
