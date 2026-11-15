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
		message := "The work admission outcome is unconfirmed. Inspect the original operation before trying again."
		operation := string(unsettled.OperationID)
		if rosterOperationID.MatchString(operation) && safeRosterErrorText(operation) == operation {
			message = "The work admission outcome for operation " + operation + " is unconfirmed. Inspect it before trying again."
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
	message := "The host could not confirm whether this send was accepted. Inspect the conversation before sending again."
	reason := "unclassified"
	if typed.UnderlyingCause.Source == "conversation.journal" {
		switch typed.UnderlyingCause.Type {
		case "command_identity_conflict", "command_operation_changed", "command_reconcile_identity":
			message, reason = "This command does not match its original request or operation. Inspect the existing operation before sending again.", "command_identity_conflict"
		case "command_already_admitted":
			message, reason = "This command was already admitted. Inspect its existing operation instead of resending.", "command_already_admitted"
		case "command_effect_uncertain":
			message, reason = "This exact command may have taken effect. Reconcile its original operation before retrying.", "command_effect_uncertain"
		case "command_in_progress":
			message, reason = "This exact command is still in progress. Wait for its original operation to settle before retrying.", "command_in_progress"
		case "command_reservation_full":
			message, reason = "Too many command outcomes are awaiting reconciliation. Inspect those operations before retrying.", "command_reservation_full"
		case "command_ownership_ambiguous":
			message, reason = "Retained command ownership is inconsistent. Inspect the original operation before retrying.", "command_ownership_ambiguous"
		case "command_identity", "command_bounds", "command_operation_missing":
			message, reason = "The original command or operation identity cannot be verified. Inspect the conversation before retrying.", "command_identity_unavailable"
		case "missing_origin":
			message, reason = "A live conversation attachment is required. Reopen the conversation before sending.", "missing_origin"
		}
	}
	return code, message, cause, reason
}
