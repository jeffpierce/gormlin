package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeHostDiagnostics(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.HostDiagnosticsRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed host diagnostics query", log)
		return
	}
	if deps.HostDiagnostics == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "host diagnostics are unavailable", log)
		return
	}
	log.Info("bridge: route", "lane", seam.LaneDiagnostic, "schema", SchemaHostDiagnostics)
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		reply, err := deps.HostDiagnostics.ReadHostDiagnostics(queryCtx, request)
		if err != nil {
			log.Error("bridge: host diagnostics query failed", "error_type", "host_diagnostics", "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Host diagnostics could not be read.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, SchemaHostDiagnostics, env.CorrelationID, reply)
		log.Info("bridge: reply", "schema", SchemaHostDiagnostics, "newest_seq", reply.Recent.NewestSeq,
			"errors_after", reply.Recent.ErrorsAfter, "warnings_after", reply.Recent.WarningsAfter,
			"entries", len(reply.Recent.Entries))
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
