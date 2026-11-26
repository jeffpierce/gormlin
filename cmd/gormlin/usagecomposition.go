package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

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
	// The supplied committed snapshot is the only config input to this consumer.
	// A nested Read would wait for this same serial consumer dispatcher, while
	// usage finalization may already hold opMu. Reconciliation takes neither.
	applyBudget := func(snapshot config.Snapshot) error {
		return store.ApplySessionBudget(seam.SessionBudgetUpdate{ConfigRevision: snapshot.Revision,
			BudgetTokens: snapshot.Config.SessionBudgetTokens, ObservedAt: time.Now().UTC()})
	}
	authority.SubscribeConsumer("usage-session-budget", applyBudget)
	// Subscribe first; the store's revision fence makes a racing newer callback
	// win over this bootstrap read. No consumer runs a config read to initialize.
	if err := applyBudget(authority.Current()); err != nil {
		log.Error("usage session budget initialization failed", "module", "usage",
			"effect", "session budget standing is unavailable until reconciliation succeeds", "cause", err.Error())
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "usage-authority",
		"configuration_revision", authority.Current().Revision)
	return store
}

// livePolicyConfig reads the configuration a policy decision was admitted
// under, whatever revision the caller names: the caller names the admission
// revision, or the provider's configuration revision when validating a provider
// selection, and this source answers with the LIVE configuration. That is the
// rule: a limit saved mid-operation applies to the next decision, even inside an
// operation that is already running; a decision already stored is not re-made.
func livePolicyConfig(authority *config.Authority, log *slog.Logger) func(context.Context, uint64) (config.Snapshot, error) {
	return func(ctx context.Context, revision uint64) (config.Snapshot, error) {
		snapshot, err := authority.Read(ctx)
		if err != nil {
			log.Warn("usage policy configuration unreadable", "effect", "usage_policy_checks_fail_until_config_readable", "module", "usage",
				"configuration_revision", revision, "cause", err.Error())
			return config.Snapshot{}, fmt.Errorf("usage policy configuration read: %w", err)
		}
		if snapshot.Revision != revision {
			log.Info("usage policy read live limits", "module", "usage",
				"requested_revision", revision, "live_revision", snapshot.Revision)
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
