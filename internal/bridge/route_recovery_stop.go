package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeRecoveryStop(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryStopRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.CommandID == "" || request.AttemptOperationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery stop requires command, conversation and attempt", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryStopAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery stopping authority is unavailable", log)
		return
	}
	// A control press: no key, it runs at once on its own goroutine and acts on the conversation's current head.
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneCancel, env, func(ctx context.Context) {
		started := time.Now()
		reply, err := authority.StopRecovery(ctx, request)
		log.Info("recovery stop served", "module", string(seam.ModuleBridge), "receipt", true, "conversation_id", request.ConversationID,
			"attempt_operation_id", request.AttemptOperationID, "outcome", reply.Outcome, "head_id", reply.HeadID, "generation", reply.Generation,
			"serve_ms", time.Since(started).Milliseconds(), "ok", err == nil)
		if err != nil {
			r.replyError(env, seam.CodeUnsafeRetry, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryStop, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
