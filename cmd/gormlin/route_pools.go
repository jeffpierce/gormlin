package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// composeRoutePools opens the route-pool store over settings.json. The message
// authority resolves pool choices from it at send, and Admin edits it over the
// bridge; both read the same section, so an edit applies to the next message.
func composeRoutePools(d windowDeps, log *slog.Logger) *routing.Store {
	return routing.NewStore(d.homes.Settings, log)
}
