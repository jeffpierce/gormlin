package provider

import (
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// HostToolWindowPolicyForRoute predicts the adapter's policy without acquiring
// a route or touching credentials. Native agents keep the catalog, as do
// ordinary adapters that do not withhold tools.
func HostToolWindowPolicyForRoute(routeType seam.OpaqueID, mode seam.ExecutionMode) seam.HostToolWindowPolicy {
	if mode == seam.ExecutionModeOrdinary {
		switch routeType {
		case providerconfig.RouteTypeOllamaLocalProxy, providerconfig.RouteTypeOllamaSubscriptionCloudHTTP,
			providerconfig.RouteTypeOllamaSubscriptionLocalRelay:
			return OllamaToolWindowPolicy{}
		}
	}
	return nil
}

// OllamaToolWindowPolicy is shared by the adapter and pre-admission estimates.
type OllamaToolWindowPolicy struct{}

// HostToolsFit is the rule for whether Gormlin's tool catalog travels with a
// request: its estimate (seam.EstimateToolDefinitionTokens) may take at most
// a quarter of the window. Context preparation keeps half of a small window
// as the reply reserve, so a quarter of the window is half of the usable
// budget, and the other half stays for the conversation. Gormlin's catalog is
// far larger than Ollama's 4,096-token default window: sending it there gets
// every turn rejected as too long, and compacting cannot shrink the tools.
func (OllamaToolWindowPolicy) HostToolsFit(toolTokens, windowTokens int64) bool {
	return toolTokens <= 0 || windowTokens <= 0 || toolTokens <= windowTokens/4
}
