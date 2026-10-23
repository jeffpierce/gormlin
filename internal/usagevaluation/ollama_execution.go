package usagevaluation

import "strings"

// The direct Ollama cloud API route. Spelled out here rather than imported so
// valuation stays free of provider-configuration dependencies.
const ollamaDirectCloudRoute = "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP"

// ollamaCloudExecution reports whether an Ollama attempt ran on Ollama's
// cloud, where published per-token rates apply. Every model on the direct
// cloud API does. On the local daemon (the signed-in relay or the local
// proxy), local and cloud models share one route, and only models tagged
// ":cloud" or "<size>-cloud" (for example "glm-5.3-flash:cloud",
// "gpt-oss:120b-cloud") leave the machine. Everything else is local inference
// with no Ollama fee, whichever lane the account bills through.
func ollamaCloudExecution(routeTypeID, model string) bool {
	if routeTypeID == ollamaDirectCloudRoute || strings.HasSuffix(model, ":cloud") {
		return true
	}
	if i := strings.LastIndex(model, ":"); i >= 0 {
		return strings.HasSuffix(model[i+1:], "-cloud")
	}
	return false
}
