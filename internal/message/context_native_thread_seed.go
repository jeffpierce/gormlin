package message

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nativeSeedShareOfUsable: a new native thread is started from the saved
// conversation itself when the prepared request (summary, uncovered rows,
// tools) is at most 1/nativeSeedShareOfUsable of the usable budget. The rows
// ride in the thread's first input, and the native agent compacts its own
// thread from there, so half leaves the thread room to work before it does.
// Larger conversations get a summary of the rows first.
const nativeSeedShareOfUsable = 2

// nativeThreadNeedsSeed: the continuation starts a new native thread for a
// conversation that has history, and its starting context is not prepared.
func nativeThreadNeedsSeed(req seam.DispatchRequest) bool {
	return req.Continuation != nil && req.Continuation.Decision.Mode == seam.ContinuationImport &&
		seam.NeedsNativeThreadSeed(req)
}

// prepareNativeThreadSeed prepares the request a new native thread starts
// from, the same way every route's context is prepared: the saved summary
// checkpoint is applied, and Gormlin summarizes only when the conversation is
// over its usual threshold. If what is left fits the seed share, it is sent
// as it is: the summary plus the committed rows it does not cover. If not,
// those rows (with the saved summary as the prior summary) are summarized
// first and the thread starts from that.
func (a *Authority) prepareNativeThreadSeed(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, budgeted **seam.DispatchContextBudget) (seam.DispatchRequest, error) {
	decision := req.Continuation.Decision
	var hostBudget *seam.DispatchContextBudget
	seeded, err := a.prepareHostContext(ctx, job, adapter, req, &hostBudget)
	if err != nil {
		return req, err
	}
	estimate, limit := job.preparedEstimate, nativeSeedLimit(hostBudget)
	fits := len(seeded.History.Entries) == 0 || (limit > 0 && estimate <= limit)
	source := "saved_conversation"
	if !fits {
		source = "summary"
		a.log.Info("message: new native thread: conversation too large to send as it is; summarizing the uncovered part",
			"module", "message", "receipt", true, "operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID,
			"conversation_id", job.cmd.ConversationID, "continuation_reason", decision.Reason,
			"estimated_tokens", estimate, "seed_limit_tokens", limit, "uncovered_entries", len(seeded.History.Entries),
			"saved_summary_bytes", len(seeded.ContextSummary))
		job.nativeThreadSeed = true
		seeded, err = a.prepareHostContext(ctx, job, adapter, req, &hostBudget)
		job.nativeThreadSeed = false
		if err != nil {
			return req, err
		}
		if seeded.ContextSummary == "" || len(seeded.History.Entries) > 0 {
			return req, fmt.Errorf("the summary for a new native thread did not cover the conversation: %d saved entries left, %d summary bytes",
				len(seeded.History.Entries), len(seeded.ContextSummary))
		}
	}
	seeded.NativeThreadSeedPrepared = true
	a.log.Info("message: new native thread starting context ready", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID, "conversation_id", job.cmd.ConversationID,
		"continuation_reason", decision.Reason, "seed_source", source, "summary_bytes", len(seeded.ContextSummary),
		"history_entries_sent", len(seeded.History.Entries), "estimated_tokens", job.preparedEstimate,
		"seed_limit_tokens", limit)
	return a.prepareNativeContext(ctx, job, adapter, seeded, budgeted)
}

// nativeSeedLimit is the seed share of the usable budget, or 0 when the
// window is not known (then only a summary is known to fit).
func nativeSeedLimit(budget *seam.DispatchContextBudget) int64 {
	if budget == nil || budget.UsableTokens <= 0 {
		return 0
	}
	return budget.UsableTokens / nativeSeedShareOfUsable
}

// redispatchForNativeThreadSeed answers a native dispatch that found, before
// any turn started, that its earlier thread cannot be continued (for example
// Codex refused the resume): the continuation already says "new thread", so
// one more dispatch prepares the new thread's starting context and starts it.
func (a *Authority) redispatchForNativeThreadSeed(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, guard *overflowGuardSink, wrapped *sequencedSink,
	first seam.DispatchOutcome, firstErr error) (seam.DispatchOutcome, error) {
	if !nativeThreadSeedAnswer(first, firstErr) || ctx.Err() != nil || job.policySuspended {
		return first, firstErr
	}
	reason := ""
	if req.Continuation != nil {
		reason = req.Continuation.Decision.Reason
	}
	a.log.Info("message: native thread not continued; dispatching again with the new thread's starting context", "module", "message",
		"receipt", true, "operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID,
		"continuation_reason", reason)
	return a.dispatchWithHTTPRetry(ctx, job, adapter, req, guard, wrapped)
}

func nativeThreadSeedAnswer(out seam.DispatchOutcome, err error) bool {
	if seam.NativeThreadSeedRequired(out.Failure) {
		return true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && seam.NativeThreadSeedRequired(pointer) {
		return true
	}
	var value seam.TypedError
	return errors.As(err, &value) && seam.NativeThreadSeedRequired(&value)
}
