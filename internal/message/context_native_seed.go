package message

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nativeThreadNeedsSummary: the continuation starts a new native thread for a
// conversation that has history, and no summary has been written for it yet.
func nativeThreadNeedsSummary(req seam.DispatchRequest) bool {
	return req.Continuation != nil && req.Continuation.Decision.Mode == seam.ContinuationImport &&
		seam.NeedsNativeSummarySeed(req)
}

// prepareNativeSummarySeed writes Gormlin's summary of the whole conversation
// and hands the native agent a request that carries that summary and none of
// the saved history. The new thread starts from it, and the native agent
// compacts its own thread from there. The saved transcript is never sent: a
// native agent keeps user messages through its own compaction, so a pasted
// transcript would stay in its context for the life of the thread.
func (a *Authority) prepareNativeSummarySeed(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, budgeted **seam.DispatchContextBudget) (seam.DispatchRequest, error) {
	decision := req.Continuation.Decision
	a.log.Info("message: new native thread starts from Gormlin's summary", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID, "conversation_id", job.cmd.ConversationID,
		"continuation_reason", decision.Reason, "history_entries", len(req.History.Entries), "saved_history_sent", false)
	job.nativeThreadSeed = true
	var hostBudget *seam.DispatchContextBudget
	seeded, err := a.prepareHostContext(ctx, job, adapter, req, &hostBudget)
	job.nativeThreadSeed = false
	if err != nil {
		return req, err
	}
	if seeded.ContextSummary == "" || len(seeded.History.Entries) > 0 {
		return req, fmt.Errorf("the summary for a new native thread did not cover the conversation: %d saved entries left, %d summary bytes",
			len(seeded.History.Entries), len(seeded.ContextSummary))
	}
	a.log.Info("message: summary ready for the new native thread", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID,
		"summary_bytes", len(seeded.ContextSummary), "continuation_reason", decision.Reason)
	return a.prepareNativeContext(ctx, job, adapter, seeded, budgeted)
}

// redispatchForNativeSummarySeed answers a native dispatch that found, before
// any turn started, that its earlier thread cannot be continued (for example
// Codex refused the resume): the continuation already says "new thread", so
// one more dispatch prepares Gormlin's summary and starts the thread from it.
func (a *Authority) redispatchForNativeSummarySeed(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, guard *overflowGuardSink, wrapped *sequencedSink,
	first seam.DispatchOutcome, firstErr error) (seam.DispatchOutcome, error) {
	if !nativeSummarySeedAnswer(first, firstErr) || ctx.Err() != nil || job.policySuspended {
		return first, firstErr
	}
	reason := ""
	if req.Continuation != nil {
		reason = req.Continuation.Decision.Reason
	}
	a.log.Info("message: native thread not continued; dispatching again with Gormlin's summary", "module", "message",
		"receipt", true, "operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID,
		"continuation_reason", reason)
	return a.dispatchWithHTTPRetry(ctx, job, adapter, req, guard, wrapped)
}

func nativeSummarySeedAnswer(out seam.DispatchOutcome, err error) bool {
	if seam.NativeSummarySeedRequired(out.Failure) {
		return true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && seam.NativeSummarySeedRequired(pointer) {
		return true
	}
	var value seam.TypedError
	return errors.As(err, &value) && seam.NativeSummarySeedRequired(&value)
}
