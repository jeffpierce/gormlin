package message

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func localCommitUncertain(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == "transcript_commit_uncertain"
}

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
	uncertain := localCommitUncertain(cause)
	if uncertain {
		result.Outcome = seam.OutcomeInterrupted
	}
	result.Error, result.PartialCommitted = &typed, false
	result.ConversationHeadID, result.ConversationGeneration = job.cmd.ConversationHeadID, job.cmd.ExpectedConversationGeneration
	receipt.Outcome, receipt.Error = result.Outcome, &typed
	log.Error("message: local commit did not acknowledge durability", "module", "message", "receipt", true,
		"decision_point", "commit", "operation_id", result.OperationID, "outcome", result.Outcome,
		"commit_uncertain", uncertain, "cause", cause.Error())
	if !uncertain {
		if err := a.recordTerminal(receipt, result); err != nil {
			log.Error("message: terminal failure retention failed", "operation_id", result.OperationID, "cause", err)
		}
	}
	// An uncertain result write may already be committed. Do not write a second
	// terminal outcome at the old head, or run the provider again to discover it.
	a.emitResultAndError(job, result, &typed, log)
	a.finalize(job, result.Outcome, &typed)
}
