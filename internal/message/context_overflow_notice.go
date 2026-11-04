package message

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Context notices are durable conversation notices anchored to the operation
// (seam.ConversationNoticeStore), so they survive reload and reopen exactly as
// other conversation notices do; the chat lists them on every poll and shows
// them after the operation's rows (frontend/src/shell/conversationNotices.ts).
// Every message is Gormlin-authored: numbers, closed codes and the model id,
// never provider or transcript text.
const (
	noticeCompactedToFit = "context_compacted_to_fit"
	noticeRetryStopped   = "context_compacted_retry_stopped"
	noticeRetryPaused    = "context_compacted_retry_paused"
	noticeRetryFailed    = "context_compacted_retry_failed"
	noticeWindowReached  = "context_window_reached"
)

// schemaContextNotice is the fallback operation frame used only when the
// durable notice cannot be recorded (no notice store, or the sending page's
// endpoint already closed). The live chat renders it
// (frontend/src/shell/contextOverflowNotice.ts); a reload does not keep it,
// and the WARN line says which store was used.
const schemaContextNotice = "gormlin.message.context_notice.v1"

type contextNoticePayload struct {
	Code        string        `json:"code"`
	Message     string        `json:"message"`
	OperationID seam.OpaqueID `json:"operation_id"`
	ObservedAt  time.Time     `json:"observed_at"`
}

// noticeReceipt is what happened to one notice, for the WARN lines.
type noticeReceipt struct {
	recorded bool
	store    string
	cause    string
}

// recordContextNotice records the durable notice, falling back to the
// operation frame. eventKey makes a repeated record idempotent.
func (a *Authority) recordContextNotice(ctx context.Context, job *dispatchJob, code, message, eventKey string) noticeReceipt {
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	cause := "notice_store_unavailable"
	if store, ok := a.store.(seam.ConversationNoticeStore); ok && job.cmd.Origin != nil {
		coord := job.cmd.Origin.AttachmentCoordinate
		if coord.ConversationID == "" {
			coord.ConversationID = job.cmd.ConversationID
		}
		notice := seam.ConversationNotice{Code: code, Message: message, AnchorOperationID: job.op.operationID}
		_, err := store.RecordConversationNotice(capture, coord, notice, seam.OpaqueID(eventKey))
		if err == nil {
			return noticeReceipt{recorded: true, store: "conversation_notice"}
		}
		cause = "conversation_notice:" + typedCauseType(err)
	}
	if a.journal == nil {
		return noticeReceipt{cause: cause + ";journal_unavailable"}
	}
	payload := contextNoticePayload{Code: code, Message: message, OperationID: job.op.operationID, ObservedAt: time.Now().UTC()}
	raw, err := json.Marshal(payload)
	if err == nil {
		_, err = a.journal.AppendFrame(capture, seam.ConversationFrame{
			FrameCoordinate: seam.FrameCoordinate{ConversationID: job.cmd.ConversationID},
			OperationID:     job.op.operationID, SchemaVersion: schemaContextNotice,
			EventKey: eventKey, Payload: raw, CreatedAt: payload.ObservedAt})
	}
	if err != nil {
		return noticeReceipt{cause: cause + ";journal_frame:" + typedCauseType(err)}
	}
	return noticeReceipt{recorded: true, store: "journal_frame", cause: cause}
}

// recordContextOverflowNotice tells the operator the conversation was
// compacted, worded for how the retry ended. It is never written beside a
// retry the provider rejected again: that failure names the compaction.
func (a *Authority) recordContextOverflowNotice(ctx context.Context, job *dispatchJob, r *contextOverflowRecovery, code, retryCause string) {
	message := contextOverflowNoticeMessage(r, job.binding.VendorModelID, code, retryCause)
	r.notice = a.recordContextNotice(ctx, job, code, message, "context-notice:"+string(r.checkpointID))
}

func contextOverflowNoticeMessage(r *contextOverflowRecovery, model, code, retryCause string) string {
	label := overflowProviderLabel(r.overflow.Provider)
	message := "Conversation compacted to fit " + provider.ModelPossessive(model) + " limit. "
	noun, sent := "retry", "retried once"
	if r.rejected.kind == rejectedContextSummary {
		message += label + " rejected Gormlin's summary request as too long, so Gormlin summarized earlier turns again in smaller pieces"
		noun, sent = "request", "sent the request"
	} else {
		message += label + " rejected the request because " + provider.OverflowCause(label, model, r.overflow) + "; Gormlin summarized earlier turns"
	}
	switch code {
	case noticeRetryStopped:
		return message + ". The " + noun + " was stopped before it finished; earlier turns stay summarized."
	case noticeRetryPaused:
		return message + ". The " + noun + " is paused; earlier turns stay summarized."
	case noticeRetryFailed:
		return message + ". The " + noun + " then failed (" + retryCause + "); earlier turns stay summarized."
	}
	return message + " and " + sent + "."
}

// noteContextOverflowCompacted runs when recovery's checkpoint is saved, just
// before the retry is sent.
func (a *Authority) noteContextOverflowCompacted(_ context.Context, job *dispatchJob, created seam.ContextCheckpoint) {
	r := job.contextOverflow
	if r == nil {
		return
	}
	r.checkpointID, r.estimatedBefore, r.estimatedAfter = created.ID, created.EstimatedTokensBefore, created.EstimatedTokensAfter
	a.logWith(job.op.operationID, job.op.traceID).Info("message: context overflow compacted", "receipt", true,
		"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision.String(),
		"provider", r.overflow.Provider, "model", job.binding.VendorModelID, "checkpoint_id", created.ID,
		"rejected_request", r.rejected.kind, "estimated_tokens_before", created.EstimatedTokensBefore,
		"estimated_tokens_after", created.EstimatedTokensAfter, "target_window_tokens", r.targetWindow,
		"target_source", r.targetSource, "reply_allowance_tokens", r.replyAllowance)
}

// logContextOverflow is the decision point: what the provider stated, which
// request it rejected, and whether this request is compacted and retried.
func (a *Authority) logContextOverflow(job *dispatchJob, req seam.DispatchRequest, r *contextOverflowRecovery, recovery, reason string) {
	o := r.overflow
	a.logWith(job.op.operationID, job.op.traceID).Log(context.Background(), warnWhen(recovery == "not_attempted"), "message: provider context overflow",
		"receipt", true, "effect", "recovery "+recovery+"; a request that is not retried ends the turn with the provider's refusal",
		"decision_point", "context_overflow_recovery", "conversation_id", job.cmd.ConversationID,
		"config_revision", job.op.configRevision.String(), "provider", o.Provider,
		"provider_code", o.ProviderCode, "limit_kind", o.LimitKind, "model", req.Binding.VendorModelID,
		"route_instance_id", req.Binding.RouteInstanceID, "limit_tokens", overflowCount(o.LimitTokens),
		"requested_tokens", overflowCount(o.RequestedTokens), "limit_source", o.LimitSource,
		"rejected_request", r.rejected.kind, "rejected_usage_attempt_id", r.rejected.attemptID,
		"rejected_estimate_tokens", r.rejected.estimate, "recovery", recovery, "reason", reason,
		"target_window_tokens", r.targetWindow, "target_source", r.targetSource,
		"target_scale", overflowTargetScale(o, r.rejected.estimate, r.targetSource))
}

func (a *Authority) logContextOverflowFinished(job *dispatchJob, r *contextOverflowRecovery,
	compaction, retry string, retryAttempt seam.OpaqueID, retryErr error) {
	causeType := ""
	if retryErr != nil {
		causeType = typedCauseType(retryErr)
	}
	a.logWith(job.op.operationID, job.op.traceID).Log(context.Background(), warnWhen(compaction == "failed" || retry == "failed" || retry == "rejected_again" || retry == "not_sent"), "message: context overflow recovery finished",
		"receipt", true, "effect", "compaction "+compaction+", retry "+retry,
		"conversation_id", job.cmd.ConversationID, "provider", r.overflow.Provider, "rejected_request", r.rejected.kind,
		"limit_tokens", overflowCount(r.overflow.LimitTokens), "requested_tokens", overflowCount(r.overflow.RequestedTokens),
		"compaction_outcome", compaction, "compaction_reason", r.failure, "checkpoint_id", r.checkpointID,
		"estimated_tokens_before", r.estimatedBefore, "estimated_tokens_after", r.estimatedAfter,
		"reply_allowance_tokens", r.replyAllowance, "retry_outcome", retry, "retry_usage_attempt_id", retryAttempt,
		"retry_cause_type", causeType, "notice_recorded", r.notice.recorded, "notice_store", r.notice.store,
		"notice_cause", r.notice.cause)
}

// overflowCount logs a stated count, or null when the provider stated none.
func overflowCount(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
