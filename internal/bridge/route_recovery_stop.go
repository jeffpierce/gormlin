package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeRecoveryStop(env Envelope, deps Deps, log *slog.Logger) {
	authority, _ := deps.Authority.(seam.RecoveryStopAuthority)
	r.serveRecoveryStop(env, authority, deps.Lanes, log)
}

func (r *Router) routeStartupRecoveryStop(env Envelope, owner func() seam.RecoveryStopAuthority, lanes *Lanes, phase string, arrived time.Time) {
	var authority seam.RecoveryStopAuthority
	if owner != nil {
		authority = owner()
	}
	log := newRouteLogger(r.log, string(seam.ModuleBridge), env.CorrelationID).With("phase", phase,
		"owner", "message_recovery", "ingress_ms", time.Since(arrived).Milliseconds())
	r.serveRecoveryStop(env, authority, lanes, log)
}

func (r *Router) serveRecoveryStop(env Envelope, authority seam.RecoveryStopAuthority, lanes *Lanes, log *slog.Logger) {
	var request seam.RecoveryStopRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.CommandID == "" || request.AttemptOperationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery stop requires command, conversation and attempt", log)
		return
	}
	if authority == nil || lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "This process has no retained provider attempt to stop.", log)
		return
	}
	// Run independently of queued requests and use only the saved attempt.
	ok, rejection := lanes.SubmitRecoveryRequest(seam.LaneCancel, env, func(ctx context.Context) {
		started := time.Now()
		reply, err := authority.StopRecovery(ctx, request)
		log.Info("recovery stop served", "module", string(seam.ModuleBridge), "receipt", true, "conversation_id", request.ConversationID,
			"attempt_operation_id", request.AttemptOperationID, "outcome", reply.Outcome, "head_id", reply.HeadID, "generation", reply.Generation,
			"serve_ms", time.Since(started).Milliseconds(), "ok", err == nil)
		if err != nil {
			log.Warn("recovery stop failed", "error", err)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Could not stop the retained provider turn.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryStop, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
