package message

import (
	"errors"
	"log/slog"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxShownCauseBytes bounds underlying_cause.message so the chat shows all of
// it: frontend/src/shell/typedFailureDetails.ts cuts at 1024 UTF-16 code
// units, and 1024 UTF-8 bytes are never more code units than that.
const maxShownCauseBytes = 1024

// notePartialCommitFailure adds a failed partial save to the provider's typed
// error. The storage cause, redacted and bounded, follows the provider's own
// cause in underlying_cause.message, where the chat shows it; the provider's
// cause stays first and is cut only to leave the storage cause in view.
func notePartialCommitFailure(typed *seam.TypedError, err error) {
	typed.UnderlyingCause.CauseChain = append(typed.UnderlyingCause.CauseChain, "partial_commit_failed: "+typedCauseType(err))
	typed.Message += " Partial work could not be saved locally."
	_, storage, _ := policyCauseText(err)
	shown, provider := "partial work not saved: "+storage, typed.UnderlyingCause.Message
	if provider != "" {
		if room := maxShownCauseBytes - len("; ") - len(shown); len(provider) > room {
			cut := max(room, 0)
			for cut > 0 && !utf8.RuneStart(provider[cut]) {
				cut--
			}
			provider = provider[:cut]
		}
		shown = provider + "; " + shown
	}
	typed.UnderlyingCause.Message = shown
}

// finishCommitFailure ends an operation whose completed reply could not be
// saved. The storage cause is shown redacted and bounded the same way as a
// failed partial save (policyCauseText), so it stays in the chat's view.
func (a *Authority) finishCommitFailure(job *dispatchJob, result seam.Result, receipt seam.Receipt, cause error, log *slog.Logger) {
	_, shown, _ := policyCauseText(cause)
	typed := seam.TypedError{Code: seam.CodeDispatchJournalFailed, Phase: seam.PhaseCommit,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: "The provider finished, but Gormlin could not save the reply. Check the conversation before sending again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "seam.MessageStore", Type: "transcript_commit_failed", Message: shown}}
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
