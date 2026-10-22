package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/contextcontrol"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolscontext "github.com/jeffpierce/gormlin/internal/tools/contextcompact"
	"log/slog"
	"time"
)

type contextControlHost struct {
	service   *contextcontrol.Authority
	store     *conversation.Store
	bootstrap seam.PalaceBootstrapService
}

func composeContextControl(cfg *message.Config, store *conversation.Store, palace *palacestore.Store, bootstrap palaceBootstrapWiring, log *slog.Logger) contextControlHost {
	service := &contextcontrol.Authority{Store: store, Palace: palace, Logger: log}
	if resolver, ok := bootstrap.bootstrapService().(contextcontrol.Bootstrap); ok {
		service.Bootstrap = resolver
	}
	cfg.RequestContextRollover, cfg.FinishContextRollover = service.Request, service.FinishPending
	cfg.NativeContextCheckpoints = store
	return contextControlHost{service: service, store: store, bootstrap: bootstrap.bootstrapService()}
}

func (h contextControlHost) register(registry *tools.Registry, authority *message.Authority) {
	registry.RegisterRich(toolscontext.Definition(), toolscontext.Handler(toolscontext.Config{Store: h.store, Bootstrap: h.bootstrap,
		RequestControlled: authority.RequestControlledCompaction, RequestSummarize: authority.RequestSummarizeCompaction}))
}

func (h contextControlHost) recover(ctx context.Context, authority *message.Authority, endpoint seam.SurfaceEndpoint) {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
			finished, _ := h.service.FinishPending(attempt, "")
			if len(finished) > 0 {
				_ = authority.ResumePendingInbox(attempt, endpoint)
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
