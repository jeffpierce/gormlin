package modeldiscovery

import (
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reresolveOpenAIImageOutput marks, at read time, the OpenAI API models this
// build offers OpenAI's hosted image_generation tool to once their account
// opts in (openai.HostsImageGeneration, the adapter's own rule). The composer
// reads the fact with the account's opt-in to say "Image generation is off
// for this account" before anyone asks; a retained inventory gets it without
// a refresh, as effort facts do (route_openai_effort.go).
func reresolveOpenAIImageOutput(routeType seam.OpaqueID, models []seam.ProviderModel) {
	if string(routeType) != providerconfig.RouteTypeOpenAIAPIHTTP {
		return
	}
	for i := range models {
		want := ""
		if openai.HostsImageGeneration(models[i].ID) {
			want = seam.ImageOutputAccountOptIn
		}
		have := ""
		if models[i].Capabilities != nil {
			have = models[i].Capabilities.ImageOutput
		}
		if have == want {
			continue
		}
		if models[i].Capabilities == nil {
			models[i].Capabilities = &seam.ModelCapabilities{}
		}
		models[i].Capabilities.ImageOutput = want
	}
}
