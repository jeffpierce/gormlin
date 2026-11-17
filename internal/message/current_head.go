package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitCurrentHead resolves caller observations before any durable acceptance
// or provider effect. Only a rolled-back head race repeats this admission; the
// selected provider and logical operation remain unchanged. After admission,
// loadDispatchHistory still fences the exact immutable accepted coordinates.
func (a *Authority) admitCurrentHead(ctx context.Context, job *dispatchJob, accepted seam.Accepted, admit admissionFunc, log *slog.Logger) (seam.Accepted, *seam.Accepted, error) {
	observedHead, observedGeneration := job.cmd.ConversationHeadID, job.cmd.ExpectedConversationGeneration
	for {
		if err := ctx.Err(); err != nil {
			return accepted, nil, err
		}
		current, failure := a.currentConversation(ctx, job.cmd)
		markAcceptStage(ctx, "current_head")
		if failure != nil {
			return accepted, nil, *failure
		}
		job.cmd.ConversationHeadID, job.cmd.ExpectedConversationGeneration = current.HeadID, current.Generation
		job.cmd.Causal.ConversationHeadID = current.HeadID
		accepted.ConversationHeadID, accepted.ExpectedConversationGeneration = current.HeadID, current.Generation
		accepted.Causal.ConversationHeadID = current.HeadID
		log.Info("message: current conversation head resolved", "decision_point", "durable_admission",
			"command_id", job.cmd.CommandID, "conversation_id", job.cmd.ConversationID,
			"caller_head", observedHead, "caller_generation", observedGeneration,
			"resolved_head", current.HeadID, "resolved_generation", current.Generation,
			"caller_observation_changed", observedHead != current.HeadID || observedGeneration != current.Generation,
			"config_revision", accepted.ConfigRevision, "receipt", true, "provider_effect", false)
		// This only reads the existing prepared refresh. Admission consumes it
		// atomically; a failed head fence rolls back before consumption.
		accepted.NativeCatalogRefresh, job.nativeRefresh = nil, nil
		refresh, err := a.acceptedNativeRefresh(ctx, job, accepted)
		if err != nil {
			return accepted, nil, err
		}
		accepted.NativeCatalogRefresh, job.nativeRefresh = refresh, refresh
		existing, err := admit(ctx, job.cmd, accepted)
		markAcceptStage(ctx, "durable_admission")
		if err == nil {
			return accepted, existing, nil
		}
		typed := typedErrorFromJournal(err)
		if typed.Code != seam.CodeGenerationStale || typed.UnderlyingCause.Source != "conversation.journal" || typed.UnderlyingCause.Type != "stale_admission_head" {
			return accepted, nil, err
		}
		log.Info("message: conversation head advanced before admission; resolving current head", "decision_point", "durable_admission",
			"conversation_id", job.cmd.ConversationID, "prior_head", current.HeadID, "prior_generation", current.Generation,
			"cause", typed.UnderlyingCause.Type, "config_revision", accepted.ConfigRevision, "receipt", true, "provider_effect", false)
	}
}
