package bridge

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sendFailurePresentation uses fixed operator-safe explanations. The compact
// bridge wire retains the code and closed refusal class, not arbitrary causes.
func sendFailurePresentation(err error) (seam.Code, string, seam.RefusalCause, string) {
	var unsettled *seam.WorkAdmissionUnsettledError
	if errors.As(err, &unsettled) && unsettled != nil {
		message := "The work admission did not finish. Send it again."
		operation := string(unsettled.OperationID)
		if rosterOperationID.MatchString(operation) && safeRosterErrorText(operation) == operation {
			message = "The work admission for operation " + operation + " did not finish. Send it again."
		}
		return seam.CodeUnsafeRetry, message, seam.RefusalUnclassified, "work_admission_unsettled"
	}
	var typed seam.TypedError
	var pointer *seam.TypedError
	if !errors.As(err, &typed) && errors.As(err, &pointer) && pointer != nil {
		typed = *pointer
	}
	code := typed.Code
	if code == "" {
		code = seam.CodeRouteUnavailable
	}
	cause := typed.CauseType.Wire()
	if cause == seam.RefusalUnclassified {
		cause = refusalForCode(code)
	}
	message := "The host could not confirm whether this send was accepted. Check the conversation, then send again if the message is missing."
	reason := "unclassified"
	if typed.UnderlyingCause.Source == "conversation.journal" {
		switch typed.UnderlyingCause.Type {
		case "command_identity_conflict", "command_operation_changed", "command_reconcile_identity":
			message, reason = "This command id was already used for a different request. Send it again as a new message.", "command_identity_conflict"
		case "command_already_admitted":
			message, reason = "This message was already sent; it was not sent again.", "command_already_admitted"
		case "command_effect_uncertain":
			message, reason = "This message was already sent; it was not sent again.", "command_effect_uncertain"
		case "command_in_progress":
			message, reason = "This message is still being sent. It was not sent again.", "command_in_progress"
		case "command_ownership_ambiguous":
			message, reason = "This command id is recorded under more than one action. Send it again as a new message.", "command_ownership_ambiguous"
		case "command_identity", "command_bounds", "command_operation_missing":
			message, reason = "This command has no usable identity. Send it again.", "command_identity_unavailable"
		case "missing_origin":
			message, reason = "A live conversation attachment is required. Reopen the conversation before sending.", "missing_origin"
		}
	}
	return code, message, cause, reason
}
