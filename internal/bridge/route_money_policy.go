package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaMoneyPolicySummary = "gormlin.money_policy.summary.v1"

func init() {
	schemaTable[KindQuery][SchemaMoneyPolicySummary] = struct{}{}
	schemaTable[KindReply][SchemaMoneyPolicySummary] = struct{}{}
}

func (r *Router) routeMoneyPolicySummary(env Envelope, deps Deps, log *slog.Logger) {
	if deps.MoneyPolicy == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Estimated-money policy measurement is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var query seam.MoneyPolicyQuery
		if err := json.Unmarshal(env.Payload, &query); err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The estimated-money query is malformed.", log)
			return
		}
		view, err := deps.MoneyPolicy.MoneyPolicySummary(ctx, query)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Estimated-money policy measurement could not be read.", log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, view)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
