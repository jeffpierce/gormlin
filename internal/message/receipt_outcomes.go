package message

import (
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// typedCauseType names the cause of err: the typed error's underlying cause
// type or code, otherwise the Go type of the error itself (bounded). A nil
// error has no cause and yields "".
func typedCauseType(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Type != "" {
			return typed.UnderlyingCause.Type
		}
		return string(typed.Code)
	}
	if err == nil {
		return ""
	}
	name := reflect.TypeOf(err).String()
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// isTypedError reports whether err carries a seam.TypedError.
func isTypedError(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed)
}

// wireOutcomeFor maps a typed error's code to the Result/Receipt outcome
// enum. ERR-CANCELLED is the only code that reports Cancelled; everything
// else that is not completed reports Failed, except ERR-STREAM-TERMINAL-LOST
// and ERR-UNSAFE-RETRY, which report Uncertain because the classifier could
// not confirm what the provider actually did. Only a ceiling the person set
// and a goal that is not active hold; ERR-POLICY-UNAVAILABLE is a failure with
// its cause (Jeff's ruling gormlin:189), never a hold waiting for a ruling.
func wireOutcomeFor(code seam.Code) seam.Outcome {
	switch code {
	case seam.CodeRequestLimit, seam.CodeTimeLimit, seam.CodeMoneyLimit, seam.CodeGoalNotActive:
		return seam.OutcomeHeld
	case seam.CodeCancelled:
		return seam.OutcomeCancelled
	case seam.CodeStreamTerminalLost, seam.CodeUnsafeRetry:
		return seam.OutcomeInterrupted
	default:
		return seam.OutcomeFailed
	}
}

// unobservedBilling is the billing fact: no provider billing signal is
// observed this phase, so observed_classification is always "unavailable" with
// evidence_kind stating why.
func unobservedBilling() seam.Billing {
	return seam.Billing{
		IntendedLane:           "",
		ObservedClassification: "unavailable",
		EvidenceKind:           "No provider billing signal is observed; no billing capability is implemented this phase.",
	}
}
