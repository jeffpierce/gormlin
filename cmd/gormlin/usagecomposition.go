package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func buildUsageStore(ctx context.Context, db *ledger.Ledger, log *slog.Logger) (*usage.Store, error) {
	store := usage.NewStore(db, log)
	importCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	count, err := store.ImportHistorical(importCtx)
	if err != nil {
		return nil, fmt.Errorf("usage historical receipt import incomplete: %w", err)
	}
	log.Info("window receipt", "module", "cli", "receipt", true,
		"stage", "usage-authority", "historical_imports", count)
	return store, nil
}

// Resolve the exact catalog metadata once alongside the accepted binding
// snapshot. Credential class describes configuration, never observed billing.
func buildUsageMetadata(cfg config.Config) (map[seam.OpaqueID]seam.UsageBindingMetadata, error) {
	metadata := make(map[seam.OpaqueID]seam.UsageBindingMetadata, len(cfg.Bindings))
	for _, binding := range cfg.Bindings {
		coordinate := binding.Coordinate
		resolved, err := config.BindingMetadata(cfg, coordinate)
		if err != nil {
			return nil, fmt.Errorf("usage binding attribution: %w", err)
		}
		metadata[coordinate.ModelBindingID] = resolved
	}
	return metadata, nil
}
