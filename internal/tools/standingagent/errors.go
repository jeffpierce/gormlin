package standingagent

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func authorityMessage(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Message != "" {
		return electionMessage(typed)
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Message != "" {
		return electionMessage(*typedPtr)
	}
	return "standing-agent configuration could not be applied"
}

func electionMessage(err seam.TypedError) string {
	switch err.UnderlyingCause.Type {
	case "agent_capture_source_invalid":
		return "The selected Palace memory must be active, have memory_type=agent_def, and have Subject exactly equal to definition.standing_agent_id."
	case "agent_body_invalid":
		if err.Message != "" {
			return err.Message
		}
		return "The selected Palace memory content must be valid flat TOON with name, enabled, and standing fields."
	case "agent_body_missing_name":
		return "The selected Palace agent_def memory is missing the required name field."
	case "agent_body_not_electable":
		return "The selected Palace agent_def memory must include name, enabled, and standing fields before election."
	default:
		return err.Message
	}
}
