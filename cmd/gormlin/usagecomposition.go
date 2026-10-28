package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// buildUsageStore builds the one usage store this process owns. NewStore
// replays the usage log into the store's own book, so every consumer (provider
// readiness, request policy, goals, alerts, pricing) must share this instance:
// a second store would hold a second book that never sees the first's appends.
func buildUsageStore(db *homes.Homes, authority *config.Authority, log *slog.Logger) *usage.Store {
	store := usage.NewStore(db, log)
	store.SetPolicyConfigSource(livePolicyConfig(authority, log))
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "usage-authority",
		"configuration_revision", authority.Current().Revision)
	return store
}

// livePolicyConfig reads the configuration a policy decision was admitted
// under. Only the live revision is kept; a decision for an older revision
// fails naming both revisions instead of judging it under newer settings.
func livePolicyConfig(authority *config.Authority, log *slog.Logger) func(context.Context, uint64) (config.Snapshot, error) {
	return func(ctx context.Context, revision uint64) (config.Snapshot, error) {
		snapshot, err := authority.Read(ctx)
		if err != nil {
			log.Warn("usage policy configuration unreadable", "module", "usage",
				"configuration_revision", revision, "cause", err.Error())
			return config.Snapshot{}, fmt.Errorf("usage policy configuration read: %w", err)
		}
		if snapshot.Revision != revision {
			log.Warn("usage policy configuration revision is not live", "module", "usage",
				"configuration_revision", revision, "live_revision", snapshot.Revision)
			return config.Snapshot{}, fmt.Errorf("usage policy: configuration revision %d is not the live revision %d (only the live revision is kept)", revision, snapshot.Revision)
		}
		return snapshot, nil
	}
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
