package webmcp

import (
	"bytes"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	errCallID      = errors.New("call_id_invalid")
	errResultShape = errors.New("result_shape_invalid")
	errResultValue = errors.New("result_value_too_large")
	errResultError = errors.New("result_error_invalid")
	errInteraction = errors.New("interaction_invalid")
)

func validCallID(id string) bool {
	return id != "" && units(id) <= seam.WebMCPMaxCallIDUnits
}

// validateResult checks a result body: exactly one of value and error, bounded
// text, and a declarative outcome only where one can occur.
func validateResult(r seam.WebMCPPageResult) error {
	if !validCallID(r.CallID) {
		return errCallID
	}
	hasValue := len(bytes.TrimSpace(r.Value)) > 0
	if r.OK == (r.Error != nil) || r.OK != hasValue {
		return errResultShape
	}
	switch r.Declarative {
	case "", seam.WebMCPDeclarativeResponded, seam.WebMCPDeclarativeAwaitingSubmit, seam.WebMCPDeclarativeDocument:
	default:
		return errResultShape
	}
	limit := seam.WebMCPMaxResultValueUnits
	if r.Declarative == seam.WebMCPDeclarativeDocument {
		limit = seam.WebMCPMaxDocumentValueUnits
	}
	if r.OK && units(string(r.Value)) > limit {
		return errResultValue
	}
	if r.Error != nil {
		if units(r.Error.Name) < 1 || units(r.Error.Name) > seam.WebMCPMaxErrorNameUnits ||
			units(r.Error.Message) > seam.WebMCPMaxErrorMessageUnits {
			return errResultError
		}
	}
	return nil
}

func validateInteraction(i seam.WebMCPPageInteraction) error {
	if !validCallID(i.CallID) || i.InteractionID == "" || units(i.InteractionID) > seam.WebMCPMaxInteractionIDUnits {
		return errInteraction
	}
	switch i.Phase {
	case seam.WebMCPInteractionRequest:
		if i.OK != nil {
			return errInteraction
		}
	case seam.WebMCPInteractionEnd:
		if i.OK == nil {
			return errInteraction
		}
	default:
		return errInteraction
	}
	return nil
}
