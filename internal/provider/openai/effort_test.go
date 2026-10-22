package openai

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestValidateParametersAcceptsOpenNativeEffortTokens(t *testing.T) {
	for _, value := range []string{"medium", "xhigh", "future_vendor_level"} {
		if err := validateParameters(seam.DispatchRequest{ReasoningEffort: value}); err != nil {
			t.Errorf("validateParameters(%q): %v", value, err)
		}
	}
	for _, value := range []string{" leading-space", "embedded\ttab", "contains\nnewline"} {
		if err := validateParameters(seam.DispatchRequest{ReasoningEffort: value}); err == nil {
			t.Errorf("validateParameters accepted invalid token %q", value)
		}
	}
}

// OpenAI rejects sampling temperature whenever reasoning effort is not none, on
// Chat Completions as on Responses; a configured temperature must not turn an
// effort-carrying turn into a 400.
func TestChatCompletionsOmitsTemperatureWithReasoningEffort(t *testing.T) {
	temperature := 0.7
	for effort, wantTemperature := range map[string]bool{"high": false, "medium": false, "none": true, "": true} {
		req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "gpt-5.1"},
			ReasoningEffort: effort, Temperature: &temperature}
		body, _, err := encodeRequest(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Fatal(err)
		}
		if _, has := wire["temperature"]; has != wantTemperature {
			t.Errorf("effort %q: temperature present=%v, want %v: %s", effort, has, wantTemperature, body)
		}
	}
}
