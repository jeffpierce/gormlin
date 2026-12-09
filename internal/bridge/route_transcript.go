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
		before := 0
		if payload.BeforeGeneration > 0 {
			before = payload.BeforeGeneration
		}
		transcript, older, err := pager.ReadDiagnosticTranscriptPage(ctx, id, before)
		if err != nil {
			log.Error("bridge: transcript.load store error", "error_type", "store", "error", err.Error())
			r.replyError(env, typedCode(err, seam.CodeRouteUnavailable), err.Error(), log)
			return
		}
		if env.SchemaVersion != SchemaTranscriptLoadPage && older != 0 {
			log.Info("bridge: transcript.load refused", "cause", "history_refresh_required", "conversation_id", id, "before_generation", older)
			r.replyTypedError(env, seam.TypedError{Code: seam.CodeProtocolUnqualified, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "history_refresh_required"}},
				seam.CodeProtocolUnqualified, "Refresh Gormlin to load this transcript in pages.", log)
			return
		}
		page := transcriptPage(transcript)
		if env.SchemaVersion == SchemaTranscriptLoadPage && older > 0 {
			page.BeforeGeneration, page.HasMore = older, true
		}
		schema := SchemaTranscriptLoad
		if env.SchemaVersion == SchemaTranscriptLoadPage {
			schema = SchemaTranscriptLoadPage
		}
		kind, out := OutboundWire(KindReply, schema, env.CorrelationID, page)
		log.Info("bridge: reply", "schema", schema, "page_cut_generation", before, "continuation_generation", page.BeforeGeneration,
			"has_more", page.HasMore, "entries", len(page.Messages), "outcome", "page_returned")
		r.post(kind, out, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rej, log)
	}
}
