package bridge

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// routeTranscriptLoad admits gormlin.transcript.load.v1 to the diagnostic
// lane. A null/empty conversation_id resolves the standing main first; an
// explicit id loads directly.
func (r *Router) routeTranscriptLoad(env Envelope, deps Deps, log *slog.Logger) {
	var payload struct {
		ConversationID *seam.OpaqueID `json:"conversation_id"`
	}
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		log.Warn("bridge: transcript.load payload decode failed", "error_type", "payload_decode", "error", err.Error())
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed transcript.load payload: "+err.Error(), log)
		return
	}

	log.Info("bridge: route", "lane", seam.LaneDiagnostic)
	ok, rej := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		var transcript seam.Transcript
		var err error
		if payload.ConversationID == nil || *payload.ConversationID == "" {
			var conv seam.Conversation
			conv, err = deps.Store.EnsureStandingMain(ctx)
			if err == nil {
				transcript, err = deps.Store.LoadTranscript(ctx, conv.ConversationID)
			}
		} else {
			transcript, err = deps.Store.LoadTranscript(ctx, *payload.ConversationID)
		}
		if err != nil {
			// Prefer the store's own typed code; an untyped store error is
			// transport-shaped, i.e. ERR-ROUTE-UNAVAILABLE (errors.go).
			code := typedCode(err, seam.CodeRouteUnavailable)
			log.Error("bridge: transcript.load store error", "error_type", "store", "error", err.Error())
			r.replyError(env, code, err.Error(), log)
			return
		}
		body := map[string]any{
			"conversation_id":   transcript.Conversation.ConversationID,
			"head_id":           transcript.Conversation.HeadID,
			"generation":        transcript.Conversation.Generation,
			"standing_agent_id": transcript.Conversation.StandingAgentID,
			"messages":          transcript.Entries,
		}
		kind, out := Outbound(KindReply, SchemaTranscriptLoad, env.CorrelationID, body)
		log.Info("bridge: reply", "schema", SchemaTranscriptLoad)
		r.post(kind, out, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rej, log)
	}
}
