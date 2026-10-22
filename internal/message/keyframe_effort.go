package message

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// keyframeEffort names the effort the request actually carries. Ollama sends
// a think value only when it is one the model advertises
// (internal/provider/ollama/request_thinking.go); any other requested level
// sends nothing and the model runs at its own default, so the keyframe must
// not tell the model it is on a level it was never given.
func keyframeEffort(binding seam.BindingCoordinate, route *seam.RouteModelCoordinate, effort string) string {
	if effort == "" || effort == seam.ProviderDefaultEffort || !strings.HasPrefix(string(binding.RouteTypeID), "RT-OLLAMA-") {
		return effort
	}
	if route != nil && route.Capabilities != nil && route.Capabilities.Thinking != nil {
		for _, value := range route.Capabilities.Thinking.Values {
			if value.Value == effort && (value.Type == "boolean" || value.Type == "string") {
				return effort
			}
		}
	}
	return "model-default"
}
