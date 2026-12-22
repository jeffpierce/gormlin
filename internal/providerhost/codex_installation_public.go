package providerhost

import (
	"log/slog"
	"slices"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// FindCodexExecutable exposes the same host resolver to compatibility callers.
// Credential homes select accounts, never a separate executable search policy.
func FindCodexExecutable(log *slog.Logger, operationID string) (string, bool) {
	result := locateCodexExecutable(log, operationID)
	return result.Path, result.Path != ""
}

// CodexPrograms are the files the enabled Codex routes start: each selected
// installation and the executable it leads to now. With no route it is the
// Codex this host would find.
func CodexPrograms(cfg config.Config, log *slog.Logger, operationID string) []string {
	var out []string
	routes := 0
	if cfg.Providers != nil {
		for _, route := range cfg.Providers.Desired.Routes {
			if !route.Enabled || route.TypeID != providerconfig.RouteTypeOpenAISubscriptionAppServer {
				continue
			}
			selection, err := decodeProcessInstallation(route.TypeID, route.Settings)
			if err != nil {
				continue // such a route starts nothing
			}
			routes++
			out = append(out, selection.Path)
			if path := resolveCodexInstallation(selection, log, operationID).Path; path != "" {
				out = append(out, path)
			}
		}
	}
	if routes == 0 {
		if path, ok := FindCodexExecutable(log, operationID); ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
