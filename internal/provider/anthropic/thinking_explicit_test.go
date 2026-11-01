package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExplicitAdaptiveThinkingMatchesSubscriptionAndAPIObservations(t *testing.T) {
	negative, positive := false, true
	for name, test := range map[string]struct {
		routeType  string
		capability *seam.ModelCapabilities
		wantWire   bool
	}{
		"subscription_unknown": {routeType: "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES", wantWire: true},
		"api_unknown":          {routeType: "RT-ANTHROPIC-API-MESSAGES", wantWire: true},
		"top_level_false": {routeType: "RT-ANTHROPIC-API-MESSAGES", capability: &seam.ModelCapabilities{
			Thinking: &seam.ModelThinkingCapability{Supported: &negative,
				Types: map[string]seam.ModelCapabilitySupport{"adaptive": {Supported: &positive}}}}, wantWire: false},
		"adaptive_false": {routeType: "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES", capability: &seam.ModelCapabilities{
			Thinking: &seam.ModelThinkingCapability{Supported: &positive,
				Types: map[string]seam.ModelCapabilitySupport{"adaptive": {Supported: &negative}}}}, wantWire: false},
	} {
		t.Run(name, func(t *testing.T) {
			binding := thinkingBinding()
			binding.RouteTypeID = seam.OpaqueID(test.routeType)
			raw, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding, Capabilities: test.capability,
				RequestSettings: &seam.ModelRequestSettings{Thinking: "adaptive", EffortMode: seam.ModelEffortProviderDefault},
				MaxTokens:       128, Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if (body["thinking"] != nil) != test.wantWire {
				t.Fatalf("thinking wire presence = %v, want %v: %s", body["thinking"] != nil, test.wantWire, raw)
			}
		})
	}
}
