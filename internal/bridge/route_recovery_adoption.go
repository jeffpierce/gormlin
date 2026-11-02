package bridge

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeRecoveryPreview(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryPreviewRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.ExpectedHeadID == "" || request.ExpectedGeneration < 0 || request.AttemptOperationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery preview requires conversation, current head and exact attempt", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryAdoptionAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery adoption authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		reply, err := authority.PreviewRecovery(ctx, request)
		if err != nil {
			r.replyError(env, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryPreview, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) routeRecoveryAdopt(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryAdoptRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.ExpectedHeadID == "" || request.ExpectedGeneration < 0 || request.CommandID == "" || request.AttemptOperationID == "" || request.ObservationID == "" || request.SnapshotID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery adoption requires command, conversation, current head, attempt, observation and snapshot", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryAdoptionAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery adoption authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		reply, err := authority.AdoptRecovery(ctx, request)
		if err != nil {
			r.replyError(env, seam.CodeUnsafeRetry, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryAdopt, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
