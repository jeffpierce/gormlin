package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cancelledError(source string) seam.TypedError {
	return seam.TypedError{
		Code: seam.CodeCancelled, Phase: seam.PhaseCancellation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "operation cancelled before the next provider effect",
		UnderlyingCause: seam.UnderlyingCause{Source: source, Type: "context_cancelled"},
	}
}

func preparationCancelled(ctx context.Context, err error) bool {
	return (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) || errors.Is(err, context.Canceled)
}

func cancelledPreparationOutcome(source string) (seam.DispatchOutcome, error) {
	typed := cancelledError(source)
	started := false
	return seam.DispatchOutcome{Started: &started, Failure: &typed}, typed
}

func dispatchFailureWins(outcome seam.DispatchOutcome, contextErr error) bool {
	return outcome.Failure != nil && !(errors.Is(contextErr, context.Canceled) && outcome.TerminalEventType == "")
}

// dispatchCause keeps host cancellation/deadline separate from provider
// dispatch failures. A cancelled context wins even when the final journal
// write returned the cancellation as dispatchErr.
func dispatchCause(dispatchErr error, ctx context.Context) *seam.UnderlyingCause {
	var contextErr error
	if ctx != nil {
		contextErr = ctx.Err()
	}
	switch {
	case errors.Is(contextErr, context.Canceled):
		// The request (cancel_request.go) wraps the cause it recorded, which
		// names who cancelled unless the operator did.
		var cause CancellationCause
		if errors.As(context.Cause(ctx), &cause) {
			return &seam.UnderlyingCause{Source: "internal/message", Type: "operation_cancelled", Message: string(cause)}
		}
		return &seam.UnderlyingCause{Source: "internal/message", Type: "execution_cancelled"}
	case errors.Is(contextErr, context.DeadlineExceeded):
		return &seam.UnderlyingCause{Source: "internal/message", Type: "execution_deadline"}
	case dispatchErr != nil:
		var qualified interface{ DispatchCause() seam.UnderlyingCause }
		if errors.As(dispatchErr, &qualified) {
			cause := qualified.DispatchCause()
			return &cause
		}
		return &seam.UnderlyingCause{Source: "seam.ProviderAdapter", Type: "dispatch_error", Message: dispatchErr.Error()}
	default:
		return nil
	}
}
