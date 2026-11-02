package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.SchemaRequestTargetsRead] = struct{}{}
	schemaTable[KindReply][seam.SchemaRequestTargetsRead] = struct{}{}
}

func (r *Router) routeRequestTargets(env Envelope, deps Deps, log *slog.Logger) {
	if deps.RequestTargets == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Request targets are unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		view, err := deps.RequestTargets.ReadRequestTargets(ctx)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Debug("request targets projected", "module", "bridge", "operation_id", env.CorrelationID,
			"configuration_revision", view.ConfigRevision, "completeness", view.Completeness,
			"target_count", len(view.Targets), "reason", view.Reason)
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, view)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
