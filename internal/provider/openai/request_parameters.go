package openai

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"math"
)

func hasOpenAIReasoningEffort(req seam.DispatchRequest) bool {
	return req.RouteModel != nil && req.RouteModel.Capabilities != nil &&
		req.RouteModel.Capabilities.Effort != nil &&
		len(req.RouteModel.Capabilities.Effort.Levels) > 0
}

func lowestOpenAIReasoningEffort(req seam.DispatchRequest) string {
	if req.RouteModel != nil && req.RouteModel.Capabilities != nil && req.RouteModel.Capabilities.Effort != nil {
		levels := req.RouteModel.Capabilities.Effort.Levels
		for _, level := range []string{"none", "minimal", "low", "medium", "high", "xhigh"} {
			if _, ok := levels[level]; ok {
				return level
			}
		}
	}
	return "low"
}

// UnsupportedSelectionError is returned only for a malformed local parameter.
// Model-specific support is established by the selected provider response.
type UnsupportedSelectionError struct{ Parameter, Model, Reason string }

func (e *UnsupportedSelectionError) Error() string {
	return fmt.Sprintf("openai: %s unsupported for %s (%s)", e.Parameter, e.Model, e.Reason)
}

// temperatureAccepted is OpenAI's rule for both endpoints: sampling temperature
// is rejected in reasoning mode, i.e. whenever reasoning effort is not none.
func temperatureAccepted(effort string) bool { return effort == "" || effort == "none" }

func validateParameters(req seam.DispatchRequest) error {
	model := req.Binding.VendorModelID
	if req.ReasoningEffort != "" && !seam.ValidReasoningEffort(req.ReasoningEffort) {
		return &UnsupportedSelectionError{Parameter: "reasoning_effort", Model: model, Reason: "must be a valid native effort token"}
	}
	if req.Temperature != nil && (math.IsNaN(*req.Temperature) || math.IsInf(*req.Temperature, 0) || *req.Temperature < 0 || *req.Temperature > 2) {
		return &UnsupportedSelectionError{Parameter: "temperature", Model: model, Reason: "must be a finite number from 0 to 2"}
	}
	return nil
}
