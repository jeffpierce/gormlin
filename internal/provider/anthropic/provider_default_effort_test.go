package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAcceptedProviderDefaultIsOmittedFromMessagesWire(t *testing.T) {
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: seam.ProviderDefaultEffort,
		MaxTokens: 2048, Temperature: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	binding := thinkingBinding()
	raw, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding,
		RequestSettings: settings, Effort: settings.Effort, MaxTokens: int(settings.MaxTokens),
		Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if _, present := body["output_config"]; present {
		t.Fatalf("provider_default leaked into Anthropic output_config: %s", raw)
	}
}
