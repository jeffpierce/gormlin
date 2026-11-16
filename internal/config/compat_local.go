package config

import (
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RouteModelRequestMetadata is RouteModelMetadata for a request about to be
// sent: on an OpenAI-compatible route its class is
// providerconfig.CompatRequestClass, from the route's saved settings and the
// last listing read for it (models; read says whether one was). Any other
// route's requests carry their lane's class and the decision is nil. The saved
// lane keeps its class either way.
func RouteModelRequestMetadata(c Config, choice seam.RouteModelIntent, models []seam.ProviderModel, read bool) (seam.UsageBindingMetadata, *providerconfig.CompatClassDecision, error) {
	metadata, err := RouteModelMetadata(c, choice)
	if err != nil {
		return metadata, nil, err
	}
	settings, ok := compatRouteSettings(c, string(choice.RouteInstanceID))
	if !ok {
		return metadata, nil, nil
	}
	decision := providerconfig.CompatRequestClass(metadata.IntendedClass, settings, providerconfig.CompatAccountListing(settings, models, read))
	metadata.IntendedClass = decision.Class
	return metadata, &decision, nil
}

// compatRouteSettings is the saved settings of an OpenAI-compatible route.
func compatRouteSettings(c Config, routeID string) (providerconfig.CompatSettings, bool) {
	if c.Providers == nil {
		return providerconfig.CompatSettings{}, false
	}
	for _, route := range c.Providers.Desired.Routes {
		if route.ID != routeID || route.TypeID != providerconfig.RouteTypeOpenAICompatHTTP {
			continue
		}
		settings, err := providerconfig.DecodeCompatSettings(route.Settings)
		return settings, err == nil
	}
	return providerconfig.CompatSettings{}, false
}

// requestClassAgrees says whether a class recorded for a request, or saved
// in a ceiling's scope, agrees with the lane class configuration resolves for
// the route: the same class, or the other one the request-class rule can give
// that route (providerconfig.CompatClassPossible). Nothing else is relaxed.
func requestClassAgrees(c Config, routeID, laneClass, class string) bool {
	if class == laneClass {
		return true
	}
	settings, ok := compatRouteSettings(c, routeID)
	return ok && providerconfig.CompatClassPossible(laneClass, settings, class)
}

// sameRequestMetadata is metadata equality where the class agrees
// (requestClassAgrees) and every other field is equal.
func sameRequestMetadata(c Config, routeID string, configured, recorded seam.UsageBindingMetadata) bool {
	class := recorded.IntendedClass
	recorded.IntendedClass = configured.IntendedClass
	return recorded == configured && requestClassAgrees(c, routeID, configured.IntendedClass, class)
}
