package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/providermodels"
)

// providerModelsToolHandler adapts the canonical config and retained inventory
// authorities to the model-facing read-only tool family.
func providerModelsToolHandler(lifetime context.Context, store *conversation.Store, providers *config.Authority,
	inventory *modeldiscovery.Authority, log *slog.Logger) tools.RichHandler {
	return providermodels.Handler(providermodels.Config{
		Lifetime: lifetime, Store: store, Providers: providers, Inventory: inventory, Logger: log,
	})
}
