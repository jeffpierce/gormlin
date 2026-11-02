package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// routeUsageHistory serves the daily graphs and the session budget standing.
// Both are computed in memory from the usage log; the query is bounded to
// the month files of the requested span.
func (r *Router) routeUsageHistory(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.UsageHistoryRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 1<<10 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		!usagelog.ValidHistoryDays(request.Days) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Usage history needs days of 30 or 90.", log)
		return
	}
	if deps.UsageHistory == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Usage history is unavailable on this host.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		started := time.Now()
		reply, err := deps.UsageHistory.UsageHistory(queryCtx, request)
		if err != nil {
			log.Warn("usage history failed", "module", "usage", "operation_id", env.CorrelationID, "days", request.Days,
				"duration_ms", time.Since(started).Milliseconds(), "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Usage history could not be read: "+err.Error(), log)
			return
		}
		log.Info("usage history reply", "module", "usage", "operation_id", env.CorrelationID, "days", reply.Days,
			"requests", reply.Requests, "unpriced", reply.Unpriced, "budget_tokens", reply.BudgetTokens,
			"sessions", reply.SessionsTotal, "duration_ms", time.Since(started).Milliseconds())
		kind, payload := OutboundWire(KindReply, seam.SchemaUsageHistory, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
