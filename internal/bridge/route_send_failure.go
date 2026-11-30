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
		return seam.CodeUnsafeRetry, "It is unclear whether the send started.", seam.RefusalUnclassified, "work_admission_unsettled"
	}
	typed := sendTypedError(err)
	code := typed.Code
	if code == "" {
		code = seam.CodeRouteUnavailable
	}
	cause := typed.CauseType.Wire()
	if cause == seam.RefusalUnclassified {
		cause = refusalForCode(code)
	}
	message := "It is unclear whether the send started."
	reason := "unclassified"
	if typed.UnderlyingCause.Source == "conversation.journal" {
		switch typed.UnderlyingCause.Type {
		case "command_identity_conflict", "command_operation_changed", "command_reconcile_identity":
			message, reason = "Gormlin refused this send because it conflicts with a saved request.", typed.UnderlyingCause.Type
		case "answer_already_forwarded":
			message, reason = "Gormlin already accepted this answer for forwarding.", "answer_already_forwarded"
		case "forward_route_target_changed":
			message, reason = "The destination conversation changed before the answer could be forwarded.", "forward_route_target_changed"
		case "command_already_admitted":
			message, reason = "Gormlin already accepted this message.", "command_already_admitted"
		case "command_effect_uncertain":
			message, reason = "This message may already be on its way.", "command_effect_uncertain"
		case "command_in_progress":
			message, reason = "This message is still being sent.", "command_in_progress"
		case "command_ownership_ambiguous":
			message, reason = "It is unclear whether this message is already on its way.", "command_ownership_ambiguous"
		case "command_identity", "command_bounds":
			message, reason = "Gormlin could not validate this send.", typed.UnderlyingCause.Type
		case "command_operation_missing":
			message, reason = "It is unclear whether the send started.", "command_operation_missing"
		case "missing_origin":
			message, reason = "Open the conversation to send a message.", "missing_origin"
		}
	}
	if typed.UnderlyingCause.Source == "internal/message" && typed.UnderlyingCause.Type == seam.HostShutdownCauseType {
		// The authority refused it at its admission fence: nothing started.
		message, reason = "Gormlin is shutting down, so this message was not sent. Send it again after Gormlin restarts.", seam.HostShutdownCauseType
	}
	if reason == "unclassified" {
		switch cause {
		case seam.RefusalCredentialUnavailable:
			message = "Gormlin refused this send because the model credentials are unavailable."
		case seam.RefusalPolicyHold:
			message = "A policy hold is blocking this send."
		case seam.RefusalContentRefused:
			message = "Gormlin refused the message content."
		case seam.RefusalMalformedRequest, seam.RefusalMissingCoordinates, seam.RefusalRequestTooLarge:
			message = "Gormlin refused this send because the request was invalid."
		}
	}
	return code, message, cause, reason
}

func sendTypedError(err error) seam.TypedError {
	var value seam.TypedError
	if errors.As(err, &value) {
		return value
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer
	}
	return seam.TypedError{}
}
