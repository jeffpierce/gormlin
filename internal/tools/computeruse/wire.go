package computeruse

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
)

var errInvalidRequest = errors.New("invalid computer_use arguments")

type toolRequest struct {
	desktop.Request
	Actions []desktop.Request `json:"actions"`
	Observe *string           `json:"observe"`
}

func decodeRequest(arguments []byte) (toolRequest, error) {
	var request toolRequest
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return toolRequest{}, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return toolRequest{}, io.ErrUnexpectedEOF
	}
	return request, nil
}

func validateSingleRequest(request toolRequest) error {
	if request.Actions != nil {
		return errInvalidRequest
	}
	if request.Observe != nil && !validObserve(*request.Observe) {
		return errInvalidRequest
	}
	return validateHostFields(request.Request)
}

func validateBatchRequest(request toolRequest) error {
	if len(request.Actions) < 1 || len(request.Actions) > 20 {
		return errInvalidRequest
	}
	if request.Observe != nil && !validObserve(*request.Observe) {
		return errInvalidRequest
	}
	if err := validateHostFields(request.Request); err != nil {
		return err
	}
	for _, step := range request.Actions {
		if !batchActionAllowed(step.Action) {
			return errInvalidRequest
		}
		if err := validateHostFields(step); err != nil {
			return err
		}
	}
	return nil
}

func validateHostFields(request desktop.Request) error {
	if request.ExpectedBounds != nil || request.Executable != "" || request.ReleaseAction != "" {
		return errInvalidRequest
	}
	return nil
}

func resolveBatchStep(envelope, step desktop.Request) desktop.Request {
	if step.WindowID == "" {
		step.WindowID = envelope.WindowID
	}
	if step.ObservationID == "" {
		step.ObservationID = envelope.ObservationID
	}
	return step
}

func validObserve(value string) bool { return value == "screenshot" || value == "none" }

func observeMode(request toolRequest) string {
	if request.Observe == nil {
		return "screenshot"
	}
	return *request.Observe
}

func batchActionAllowed(action string) bool {
	switch action {
	case "windows", "inspect", "screenshot", "invoke", "set_value", "toggle", "select", "expand", "collapse", "scroll_into_view", "scroll", "focus", "activate", "move", "click", "double_click", "right_click", "drag", "type_text", "key":
		return true
	default:
		return false
	}
}

func stateChanging(action string) bool {
	switch action {
	case "click", "double_click", "right_click", "drag", "move", "scroll", "key", "type_text", "invoke", "set_value", "toggle", "select", "expand", "collapse", "focus", "activate", "scroll_into_view":
		return true
	default:
		return false
	}
}

func readOnly(action string) bool {
	switch action {
	case "screenshot", "windows", "inspect", "status", "window_rect":
		return true
	default:
		return false
	}
}
