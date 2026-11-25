package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaImageImport = seam.SchemaImageImport

type (
	ImageImportRequest = seam.ImageImportRequest
	ImageImportReply   = seam.ImageImportReply
)

func init() {
	schemaTable[KindCommand][SchemaImageImport] = struct{}{}
	schemaTable[KindReply][SchemaImageImport] = struct{}{}
}

func (r *Router) routeImageImport(env Envelope, deps Deps, log *slog.Logger) {
	if deps.ImageImport == nil || deps.Endpoint == nil || deps.Conversations == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Attachment import is unavailable.", log)
		return
	}
	var payload ImageImportRequest
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed attachment import request.", log)
		return
	}
	validID := func(value string) bool { return len(value) > 0 && len(value) <= 128 }
	if !validID(payload.PageToken) || !validID(payload.DraftID) || !validID(string(payload.ConversationID)) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Attachment import requires its page, draft and conversation.", log)
		return
	}
	lane := seam.LaneCommand
	switch payload.Action {
	case imageimport.ActionBegin, imageimport.ActionChunk, imageimport.ActionCommit:
	case imageimport.ActionStatus:
		lane = seam.LaneDiagnostic
	case imageimport.ActionAbort:
		lane = seam.LaneCancel
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Unknown attachment import action.", log)
		return
	}
	coordinate := seam.AttachmentCoordinate{Endpoint: *deps.Endpoint, AttachmentID: payload.AttachmentID,
		AttachmentRevision: payload.AttachmentRevision, ConversationID: payload.ConversationID}
	// The upload belongs to the conversation, page and draft. The attachment the
	// page held when it began is not part of the key: the attachment can be
	// replaced mid-upload and the user's file must still land in their draft.
	owner, err := json.Marshal(struct {
		Endpoint       seam.SurfaceEndpoint
		ConversationID seam.OpaqueID
		PageToken      string
	}{*deps.Endpoint, payload.ConversationID, payload.PageToken})
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Image import owner could not be encoded.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// The import never refuses because the attachment moved: the bytes go back
		// to the page's own draft. The change is recorded once, when the upload begins.
		if payload.Action == imageimport.ActionBegin {
			if _, err := deps.Conversations.ValidateAttachment(ctx, coordinate); err != nil {
				log.Info("image import attachment not current", "module", string(seam.ModuleBridge), "operation_id", env.CorrelationID,
					"conversation_id", payload.ConversationID, "attachment_id", payload.AttachmentID,
					"decision", "import_bound_to_conversation", "cause", "attachment_not_current")
			}
		}
		result, err := deps.ImageImport(ctx, string(owner), payload.ImageImportUpload)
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
		kind, body := OutboundWire(KindReply, SchemaImageImport, env.CorrelationID, result)
		r.post(kind, body, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
