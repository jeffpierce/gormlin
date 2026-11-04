package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteReplyStoppedAtContextWindow tells the operator a reply was cut off at
// the context window (seam.ReplyStoppedAtContextWindow: Anthropic
// model_context_window_exceeded, or Ollama stopping at num_ctx). The outcome
// is max_tokens, so no cut-off tool call runs. The conversation is now at the
// window: the next request is over the limit and the provider's rejection is
// compacted and retried by dispatchWithOverflowRecovery.
func (a *Authority) noteReplyStoppedAtContextWindow(ctx context.Context, job *dispatchJob, req seam.DispatchRequest, outcome seam.DispatchOutcome) {
	if req.Purpose != "" || !seam.ReplyStoppedAtContextWindowOf(outcome) {
		return
	}
	model := req.Binding.VendorModelID
	message := "The reply stopped at " + provider.ModelPossessive(model) + " context window, so it is cut off"
	if len(outcome.ToolCalls) > 0 {
		message += " and its unfinished tool call was not run"
	}
	message += ". Gormlin compacts the conversation automatically when your next message does not fit; use /compact summarize to compact it now."
	attempt := job.currentUsageAttemptID
	receipt := a.recordContextNotice(ctx, job, noticeWindowReached, message,
		"context-window:"+string(job.op.operationID)+":"+string(attempt))
	a.logWith(job.op.operationID, job.op.traceID).Log(ctx, warnWhen(!receipt.recorded), "message: reply stopped at context window", "receipt", true,
		"effect", "the reply is cut off at the model's window; the chat notice says how to continue",
		"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision.String(),
		"model", model, "route_instance_id", req.Binding.RouteInstanceID, "usage_attempt_id", attempt,
		"tool_calls_not_run", len(outcome.ToolCalls), "notice_recorded", receipt.recorded,
		"notice_store", receipt.store, "notice_cause", receipt.cause)
}
