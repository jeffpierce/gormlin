package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	provcodex "github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/recoverypolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

func buildRecoveryInspectors(cfg config.Config, log *slog.Logger) map[seam.OpaqueID]seam.ProviderRecoveryInspector {
	result := map[seam.OpaqueID]seam.ProviderRecoveryInspector{}
	for _, binding := range cfg.Bindings {
		if string(binding.Coordinate.RouteTypeID) == routeTypeCodexAppServer {
			result[binding.Coordinate.ModelBindingID] = provcodex.NewRecoveryInspector(func() provcodex.Transport { return newCodexTransport(log) }, log)
		}
	}
	return result
}

func (hostClassifier) ClassifyRecovery(ctx context.Context, e seam.RecoveryEvidence) seam.RecoveryAttemptView {
	return recoverypolicy.Classify(ctx, e)
}
