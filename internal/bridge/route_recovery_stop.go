package bridge

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeRecoveryStop(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryStopRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.ExpectedHeadID == "" || request.ExpectedGeneration < 0 || request.CommandID == "" || request.AttemptOperationID == "" || request.ObservationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery stop requires command, conversation, current head, attempt and observation", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryStopAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery stopping authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCancel, env.CorrelationID, func(ctx context.Context) {
		reply, err := authority.StopRecovery(ctx, request)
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
