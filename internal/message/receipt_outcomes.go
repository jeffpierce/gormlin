package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func isLedgerBusy(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeLedgerBusy
}

func typedCauseType(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Type != "" {
			return typed.UnderlyingCause.Type
		}
		return string(typed.Code)
	}
	return "unknown"
}

// wireOutcomeFor maps a typed error's code to the Result/Receipt outcome
// enum. ERR-CANCELLED is the only code that reports Cancelled; everything
// else that is not completed reports Failed, except ERR-STREAM-TERMINAL-LOST
// and ERR-UNSAFE-RETRY, which report Uncertain because the classifier could
// not confirm what the provider actually did (wire-contract.v1.md:89, C5).
func wireOutcomeFor(code seam.Code) seam.Outcome {
	switch code {
	case seam.CodeRequestLimit, seam.CodeTimeLimit, seam.CodeMoneyLimit, seam.CodePolicyUnavailable:
		return seam.OutcomeHeld
	case seam.CodeCancelled:
		return seam.OutcomeCancelled
	case seam.CodeStreamTerminalLost, seam.CodeUnsafeRetry:
		return seam.OutcomeUncertain
	default:
		return seam.OutcomeFailed
	}
}

// unknownBilling is the F01 billing fact: no provider billing signal is
// observed this phase, so observed_classification is always "unknown" with
// evidence_kind stating why (wire-contract.v1.md's receipt table, "unknown is
// a valid value").
func unknownBilling() seam.Billing {
	return seam.Billing{
		IntendedLane:           "",
		ObservedClassification: "unknown",
		EvidenceKind:           "F01 does not observe a provider billing signal; no billing capability is implemented this phase.",
	}
}
