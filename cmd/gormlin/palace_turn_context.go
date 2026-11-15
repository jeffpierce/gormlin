package main

import (
	"context"
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacecontext"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both native and ordinary chat use the one MessageAuthority preparation port.
// Scope comes from its accepted definition/settings, never this composition.
func composePalaceTurnContext(store *palacestore.Store, bootstrap palaceBootstrapWiring, recall palaceRecallWiring, log *slog.Logger) seam.PalaceTurnContextService {
	if store == nil || bootstrap.service == nil {
		return nil
	}
	whiff := palacecontext.ScopedWhiffFunc(func(ctx context.Context, database, prompt string) (palacestore.WhiffPayload, error) {
		pipeline := palacestore.NewWhiffPipeline(palacestore.WhiffPipelineConfig{
			Recall: recall.Service, Source: store, Embedder: palacestore.NewStoreWhiffEmbedder(store),
			Databases: []string{database}, Log: log,
		})
		observation := pipeline.Run(ctx, prompt, "")
		if err := ctx.Err(); err != nil {
			return observation.Payload, err
		}
		if observation.Degraded {
			return observation.Payload, palacecontext.WhiffDegraded(observation.DegradedCause)
		}
		return observation.Payload, nil
	})
	return palacecontext.New(bootstrap.service, whiff, log)
}
