package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.SchemaConversationTurnRoutes] = struct{}{}
	schemaTable[KindReply][seam.SchemaConversationTurnRoutes] = struct{}{}
}

// routeTurnRoutes answers which account/payer and model answered each named
// turn. It is a bounded local ledger read on the diagnostic lane.
func (r *Router) routeTurnRoutes(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.TurnRouteQuery
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if env.Kind != KindQuery || len(env.Payload) > 64*1024 || decoder.Decode(&request) != nil || requireEOF(decoder) != nil ||
		!boundedModelText(string(request.ConversationID)) || len(request.OperationIDs) > seam.MaxTurnRouteOperations {
		r.replyError(env, seam.CodeProtocolUnqualified, "This turn-route read was not well formed.", log)
		return
	}
	for _, id := range request.OperationIDs {
		if !boundedModelText(string(id)) {
			r.replyError(env, seam.CodeProtocolUnqualified, "This turn-route read was not well formed.", log)
			return
		}
	}
	reader, ok := deps.Usage.(seam.TurnRouteReader)
	if !ok || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Turn routes are unavailable: the usage store is not open.", log)
		return
	}
	accepted, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		started := time.Now()
		turns, err := reader.ReadTurnRoutes(queryCtx, request.ConversationID, request.OperationIDs)
		if err != nil {
			log.Warn("turn route read failed", "module", "usage", "conversation_id", request.ConversationID,
				"requested", len(request.OperationIDs), "error", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Gormlin could not read which account answered these turns.", log)
			return
		}
		log.Debug("turn route read", "module", "usage", "conversation_id", request.ConversationID,
			"requested", len(request.OperationIDs), "found", len(turns), "duration_ms", time.Since(started).Milliseconds())
		reply := seam.TurnRouteReply{SchemaVersion: seam.SchemaConversationTurnRoutes, ConversationID: request.ConversationID, Turns: turns}
		kind, payload := Outbound(KindReply, seam.SchemaConversationTurnRoutes, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
