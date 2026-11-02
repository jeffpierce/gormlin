package bridge

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

func (r *Router) routeRecoveryInspect(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryInspectRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.ExpectedHeadID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery inspection requires conversation and current head", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		reply, err := authority.InspectRecovery(ctx, request)
		if err != nil {
			r.replyError(env, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryInspect, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) routeRecoveryContinue(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryContinueRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.ExpectedHeadID == "" || request.CommandID == "" || request.AttemptOperationID == "" || request.ObservationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery continuation requires command, conversation, current head, attempt and observation", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		reply, err := authority.ContinueRecovery(ctx, request)
		if err != nil {
			r.replyError(env, seam.CodeUnsafeRetry, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryContinue, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
