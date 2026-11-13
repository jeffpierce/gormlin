package usagevaluation

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The direct Ollama cloud API route. Spelled out here rather than imported so
// valuation stays free of provider-configuration dependencies.
const ollamaDirectCloudRoute = "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP"

// ollamaCloudExecution reports whether an Ollama attempt ran on Ollama's
// cloud, where published per-token rates apply, and the basis for that answer.
// Every model on the direct cloud API does. On the local daemon (the
// signed-in relay or the local proxy), local and cloud models share one route,
// and the destination the daemon reported before the request was sent decides:
// remote coordinates mean Ollama's cloud ran it, a listed model without them
// ran on this computer with no Ollama fee. Only an attempt with no observation
// (recorded before it existed, or whose daemon answered neither model read)
// falls back to the name: ":cloud" or "<size>-cloud" (for example
// "gpt-oss:120b-cloud") leaves the machine, anything else is local.
func ollamaCloudExecution(routeTypeID, model string, observed seam.ObservedDestination) (bool, string) {
	switch {
	case routeTypeID == ollamaDirectCloudRoute:
		return true, "direct_cloud_route"
	case observed == seam.DestinationRemote:
		return true, "observed_remote"
	case observed == seam.DestinationLocal:
		return false, "observed_local"
	case strings.HasSuffix(model, ":cloud"):
		return true, "name_suffix_without_observation"
	}
	if i := strings.LastIndex(model, ":"); i >= 0 && strings.HasSuffix(model[i+1:], "-cloud") {
		return true, "name_suffix_without_observation"
	}
	return false, "name_without_cloud_suffix_or_observation"
}
