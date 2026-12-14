package message

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) finishCommitFailure(job *dispatchJob, result seam.Result, receipt seam.Receipt, cause error, log *slog.Logger) {
	typed := seam.TypedError{Code: seam.CodeDispatchJournalFailed, Phase: seam.PhaseCommit,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: "The provider finished, but Gormlin could not save the reply. Check the conversation before sending again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "seam.MessageStore", Type: "transcript_commit_failed", Message: cause.Error()}}
	var existing seam.TypedError
	if errors.As(cause, &existing) {
		typed = existing
	}
	result.Outcome = seam.OutcomeFailed
	result.Error, result.PartialCommitted = &typed, false
	result.ConversationHeadID, result.ConversationGeneration = job.cmd.ConversationHeadID, job.cmd.ExpectedConversationGeneration
	receipt.Outcome, receipt.Error = result.Outcome, &typed
	// The provider finished: its work was seen, but the transcript does not
	// hold it.
	turn := job.op.turn
	turn.Set("commit_cause", operatorText(cause.Error()))
	turn.SetEffect(seam.EffectObserved)
	if err := a.recordTerminal(receipt, result); err != nil {
		log.Error("message: terminal failure retention failed", "operation_id", result.OperationID, "cause", err)
	}
	a.emitResultAndError(job, result, &typed, log)
	a.finalize(job, result.Outcome, &typed)
}
