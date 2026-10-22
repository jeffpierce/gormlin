package openai

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAcceptedProviderDefaultIsOmittedFromChatAndResponsesWire(t *testing.T) {
	settings, err := seam.CaptureAcceptedModelRequestSettings(seam.GeneralSettings{ThinkingLevel: seam.ProviderDefaultEffort,
		MaxTokens: 2048, Temperature: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("hello")},
		Binding: seam.BindingCoordinate{VendorModelID: "gpt-4.1"}, RequestSettings: settings,
		ReasoningEffort: settings.Effort, MaxTokens: settings.MaxTokens}
	chatRaw, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]json.RawMessage
	if err := json.Unmarshal(chatRaw, &chat); err != nil {
		t.Fatal(err)
	}
	if _, present := chat["reasoning_effort"]; present {
		t.Fatalf("provider_default leaked into Chat Completions: %s", chatRaw)
	}
	responsesRaw, err := encodeResponsesRequest(chatRaw)
	if err != nil {
		t.Fatal(err)
	}
	var responses map[string]json.RawMessage
	if err := json.Unmarshal(responsesRaw, &responses); err != nil {
		t.Fatal(err)
	}
	var reasoning map[string]json.RawMessage
	if err := json.Unmarshal(responses["reasoning"], &reasoning); err != nil {
		t.Fatalf("provider_default reasoning summary opt-in missing: %s (%v)", responsesRaw, err)
	}
	if _, present := reasoning["effort"]; present {
		t.Fatalf("provider_default leaked an effort override into Responses reasoning: %s", responsesRaw)
	}
	if string(reasoning["summary"]) != `"auto"` {
		t.Fatalf("Responses summary opt-in = %s, want auto: %s", reasoning["summary"], responsesRaw)
	}
}
