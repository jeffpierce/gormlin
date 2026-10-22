package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaGlobalWork = "gormlin.global-work.query.v1"

func init() {
	schemaTable[KindQuery][SchemaGlobalWork] = struct{}{}
	schemaTable[KindReply][SchemaGlobalWork] = struct{}{}
}

func (r *Router) routeGlobalWork(env Envelope, deps Deps, log *slog.Logger) {
	if deps.GlobalWork == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Global host work is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		value, err := deps.GlobalWork.GlobalWorkCounts(ctx)
		if err != nil {
			r.replyError(env, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, value)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
