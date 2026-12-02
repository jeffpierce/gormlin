package main

import (
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacecontext"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both native and ordinary chat use the one MessageAuthority preparation port.
// Scope comes from its accepted definition/settings, never this composition:
// the whiff searches every database the turn's routing names plus the
// profile's configured extra databases (palacecontext.NewStoreWhiff).
func composePalaceTurnContext(store *palacestore.Store, bootstrap palaceBootstrapWiring, recall palaceRecallWiring, log *slog.Logger) seam.PalaceTurnContextService {
	if store == nil || bootstrap.service == nil {
		return nil
	}
	return palacecontext.New(bootstrap.service, palacecontext.NewStoreWhiff(store, recall.recallService(), log), log)
}
