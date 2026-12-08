package bridge

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type diagnosticTranscriptPager interface {
	ReadDiagnosticTranscriptPage(context.Context, seam.OpaqueID, int) (seam.Transcript, int, error)
}

// The v1 exchange has no continuation field. It can return a complete
// one-page transcript or a typed refresh requirement.
func (r *Router) routeTranscriptLoad(env Envelope, deps Deps, log *slog.Logger) {
	var payload seam.TranscriptLoadRequest
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		log.Warn("bridge: transcript.load payload decode failed", "error_type", "payload_decode", "error", err.Error())
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed transcript.load payload: "+err.Error(), log)
		return
	}
	log.Info("bridge: route", "lane", seam.LaneDiagnostic)
	ok, rej := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		id := seam.OpaqueID("")
		if payload.ConversationID != nil {
			id = *payload.ConversationID
		}
		if id == "" {
			conv, err := deps.Store.EnsureStandingMain(ctx)
			if err != nil {
				r.replyError(env, typedCode(err, seam.CodeRouteUnavailable), err.Error(), log)
				return
			}
			id = conv.ConversationID
		}
		pager, ok := deps.Store.(diagnosticTranscriptPager)
		if !ok {
			log.Warn("bridge: transcript.load refused", "cause", "transcript_page_unavailable", "conversation_id", id)
			r.replyError(env, seam.CodeRouteUnavailable, "Transcript paging is unavailable.", log)
			return
		}
		transcript, older, err := pager.ReadDiagnosticTranscriptPage(ctx, id, 0)
		if err != nil {
			log.Error("bridge: transcript.load store error", "error_type", "store", "error", err.Error())
			r.replyError(env, typedCode(err, seam.CodeRouteUnavailable), err.Error(), log)
			return
		}
		if older != 0 {
			log.Info("bridge: transcript.load refused", "cause", "history_refresh_required", "conversation_id", id, "before_generation", older)
			r.replyErrorCauseDetail(env, seam.CodeProtocolUnqualified, "Refresh Gormlin to load this transcript in pages.", seam.RefusalUnclassified, "history_refresh_required", log)
			return
		}
		kind, out := OutboundWire(KindReply, SchemaTranscriptLoad, env.CorrelationID, transcriptPage(transcript))
		log.Info("bridge: reply", "schema", SchemaTranscriptLoad)
		r.post(kind, out, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rej, log)
	}
}
