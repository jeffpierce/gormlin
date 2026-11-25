package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeRecoveryInspect(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.RecoveryInspectRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery inspection requires a conversation", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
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
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.ConversationID == "" || request.CommandID == "" || request.AttemptOperationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "recovery continuation requires command, conversation and attempt", log)
		return
	}
	authority, ok := deps.Authority.(seam.RecoveryAuthority)
	if !ok {
		r.replyError(env, seam.CodeRouteUnavailable, "recovery authority is unavailable", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneCommand, env, func(ctx context.Context) {
		started := time.Now()
		reply, err := authority.ContinueRecovery(ctx, request)
		log.Info("recovery continue served", "module", string(seam.ModuleBridge), "receipt", true, "conversation_id", request.ConversationID,
			"attempt_operation_id", request.AttemptOperationID, "command_id", request.CommandID, "outcome", reply.Outcome,
			"head_id", reply.HeadID, "generation", reply.Generation, "serve_ms", time.Since(started).Milliseconds(), "ok", err == nil)
		if err != nil {
			log.Warn("recovery continue failed", "module", string(seam.ModuleBridge), "conversation_id", request.ConversationID,
				"attempt_operation_id", request.AttemptOperationID, "code", string(typedCode(err, seam.CodeRouteUnavailable)), "error", err)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, recoveryContinueText(err), log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.SchemaRecoveryContinue, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// recoveryContinueText is what the person reads when Continue fails: the
// host's own plain message when it typed one, never a raw Go error string
// (that goes to the log above).
func recoveryContinueText(err error) string {
	var value seam.TypedError
	if errors.As(err, &value) && value.Message != "" {
		return value.Message
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.Message != "" {
		return pointer.Message
	}
	return "Gormlin could not continue from the saved conversation. Check the reply's state again."
}
