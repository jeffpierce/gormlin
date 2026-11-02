package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaImageImport = "gormlin.image.import.v1"

func init() {
	schemaTable[KindCommand][SchemaImageImport] = struct{}{}
	schemaTable[KindReply][SchemaImageImport] = struct{}{}
}

func (r *Router) routeImageImport(env Envelope, deps Deps, log *slog.Logger) {
	if deps.ImageImport == nil || deps.Endpoint == nil || deps.Conversations == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Attachment import is unavailable.", log)
		return
	}
	var payload struct {
		imageimport.Request
		PageToken          string        `json:"page_token"`
		ConversationID     seam.OpaqueID `json:"conversation_id"`
		AttachmentID       seam.OpaqueID `json:"attachment_id"`
		AttachmentRevision int64         `json:"attachment_revision"`
	}
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed attachment import request.", log)
		return
	}
	validID := func(value string) bool { return len(value) > 0 && len(value) <= 128 }
	if !validID(payload.PageToken) || !validID(payload.DraftID) ||
		!validID(string(payload.ConversationID)) || !validID(string(payload.AttachmentID)) || payload.AttachmentRevision < 1 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Attachment import requires its exact page, draft and conversation attachment.", log)
		return
	}
	lane := seam.LaneCommand
	switch payload.Action {
	case "begin", "chunk", "commit":
	case "status":
		lane = seam.LaneDiagnostic
	case "abort":
		lane = seam.LaneCancel
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Unknown attachment import action.", log)
		return
	}
	coordinate := seam.AttachmentCoordinate{Endpoint: *deps.Endpoint, AttachmentID: payload.AttachmentID,
		AttachmentRevision: payload.AttachmentRevision, ConversationID: payload.ConversationID}
	owner, err := json.Marshal(struct {
		Endpoint       seam.SurfaceEndpoint
		ConversationID seam.OpaqueID
		AttachmentID   seam.OpaqueID
		Revision       int64
		PageToken      string
	}{*deps.Endpoint, payload.ConversationID, payload.AttachmentID, payload.AttachmentRevision, payload.PageToken})
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Image import owner could not be encoded.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// An expired surface may still abort its own transient bytes. It may
		// not obtain or publish content through a detached attachment.
		if payload.Action != "abort" {
			if _, err := deps.Conversations.ValidateAttachment(ctx, coordinate); err != nil {
				r.replyTypedError(env, err, seam.CodeAttachmentStale, err.Error(), log)
				return
			}
		}
		result, err := deps.ImageImport(ctx, string(owner), payload.Request)
		if err != nil {
			var typed *imageimport.Error
			code := seam.CodeRouteUnavailable
			if errors.As(err, &typed) {
				code = seam.Code(typed.Code)
			}
			r.replyError(env, code, err.Error(), log)
			return
		}
		log.Info("image import reply", "action", payload.Action, "upload_id", result.UploadID,
			"state", result.State, "offset", result.Offset, "error_code", result.ErrorCode)
		kind, body := Outbound(KindReply, SchemaImageImport, env.CorrelationID, result)
		r.post(kind, body, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
