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
	registry.MustMountFamily(tools.IntrospectFamily, tools.Member{Rename: map[string]string{"controlled": "compact_controlled", "summarize": "compact_summarize"}, Text: "Request context compaction. compact_controlled is preferred: provide a concise session_summary and handoff (each at most 64 KiB). The host applies its captured workspace .palace.toon route, then an optional configured profile and explicit role overrides. Without any profile route, the resolved scope must include both sessions and handoff roles, which are where closeout records are stored. The host records the request now and performs the handoff/new-conversation/bootstrap after this operation ends; a requested result is not completion. compact_summarize asks the host to summarize the current operation before its next provider request. When this operation already saved a summary and no tool result or new input has reached it since, the result names that checkpoint and no second summary is made. Do not invoke compact_summarize to start a new human turn.", Def: toolscontext.Definition(),
		Handler: toolscontext.Handler(toolscontext.Config{Store: h.store, Bootstrap: h.bootstrap,
			RequestControlled: authority.RequestControlledCompaction, RequestSummarize: authority.RequestSummarizeCompaction})})
}

func (h contextControlHost) recover(ctx context.Context, authority *message.Authority, endpoint seam.SurfaceEndpoint) {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
			// FinishPending logs its own failures. ResumePendingInbox also runs
			// on every work executor pass, which logs its failures.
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
