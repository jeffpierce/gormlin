package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaTimePolicySummary = "gormlin.time_policy.summary.v1"

func init() {
	schemaTable[KindQuery][SchemaTimePolicySummary] = struct{}{}
	schemaTable[KindReply][SchemaTimePolicySummary] = struct{}{}
}

func (r *Router) routeTimePolicySummary(env Envelope, deps Deps, log *slog.Logger) {
	if deps.TimePolicy == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Elapsed-time policy measurement is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var query seam.TimePolicyQuery
		if err := json.Unmarshal(env.Payload, &query); err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The elapsed-time query is malformed.", log)
			return
		}
		view, err := deps.TimePolicy.TimePolicySummary(ctx, query)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, view)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
