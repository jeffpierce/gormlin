package config

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// upgradeNativeInstallations rewrites the saved desired provider configuration
// so native installations follow installed updates. The caller persists the
// result when changed is true.
func upgradeNativeInstallations(previous Snapshot) (next Snapshot, changed bool, err error) {
	if previous.Config.Providers == nil {
		return previous, false, nil
	}
	next = cloneSnapshot(previous)
	routes, err := normalizeCurrentInstallations(&next.Config)
	if err != nil {
		return Snapshot{}, false, err
	}
	if len(routes) == 0 {
		return previous, false, nil
	}
	if previous.Revision >= uint64(^uint64(0)>>1) {
		return Snapshot{}, false, configError(seam.CodeConfigInvalid, "revision_exhausted", "The settings revision cannot advance.")
	}
	next.Revision++
	return next, true, nil
}

func normalizeCurrentInstallations(cfg *Config) ([]string, error) {
	var routes []string
	if cfg.Providers == nil {
		return routes, nil
	}
	for index := range cfg.Providers.Desired.Routes {
		route := &cfg.Providers.Desired.Routes[index]
		if route.TypeID != providerconfig.RouteTypeOpenAISubscriptionAppServer {
			continue
		}
		var settings providerconfig.ProcessSettings
		if err := json.Unmarshal(route.Settings, &settings); err != nil {
			return nil, err
		}
		if settings.Executable == "" {
			continue
		}
		upgraded, err := providerconfig.NormalizeProcessInstallation(route.Settings)
		if err != nil {
			return nil, err
		}
		route.Settings = upgraded
		routes = append(routes, route.ID)
	}
	return routes, nil
}
