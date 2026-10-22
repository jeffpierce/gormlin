package bridge

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.CodexInstallSchema] = struct{}{}
	schemaTable[KindCommand][seam.CodexInstallSchema] = struct{}{}
	schemaTable[KindReply][seam.CodexInstallSchema] = struct{}{}
}

func (r *Router) routeCodexInstallOwned(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Lanes == nil || deps.Endpoint == nil || deps.Endpoint.PrincipalID == "" {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Codex installation is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	lane := seam.LaneCommand
	if env.Kind == KindQuery {
		lane = seam.LaneDiagnostic
	} else if request, ok := decodeCodexInstall(env.Payload); ok && request.Action == seam.CodexInstallActionCancel {
		lane = seam.LaneCancel
	}
	ok, rejection := deps.Lanes.SubmitRecovery(lane, env.CorrelationID, func(ctx context.Context) {
		if ctx.Err() == nil {
			r.RouteCodexInstall(ctx, env, deps.CodexInstall, log)
		}
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
