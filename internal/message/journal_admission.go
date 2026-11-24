package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func conversationBusyError(reason string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeConversationBusy, Phase: seam.PhaseValidation,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
		Message:         "conversation is busy; retry after its active operation or recovery mutation finishes",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "conversation_busy", Message: reason}}
}

func typedErrorFromJournal(err error) seam.TypedError {
	var value seam.TypedError
	if errors.As(err, &value) {
		return value
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer
	}
	return seam.TypedError{Code: seam.CodeDispatchJournalFailed, Phase: seam.PhaseCommit,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention,
		Message: "The request could not be recorded before sending. Try again in a moment.", UnderlyingCause: seam.UnderlyingCause{
			Source: "seam.DispatchJournal", Type: "journal_admission_failed", Message: err.Error()}}
}
