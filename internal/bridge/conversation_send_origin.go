package bridge

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type sendAttachmentOwner interface {
	CurrentSendAttachment(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (seam.AttachmentCoordinate, error)
}

// The router supplies the endpoint. Page input supplies only the destination.
func resolveSendAttachment(ctx context.Context, deps Deps, log *slog.Logger, schema string, id, requestID seam.OpaqueID) (seam.AttachmentCoordinate, error) {
	attrs := []any{"module", string(seam.ModuleBridge), "schema", schema, "conversation_id", id, "request_id", requestID}
	owner, ok := deps.Conversations.(sendAttachmentOwner)
	if !ok || deps.Endpoint == nil {
		log.Warn("conversation send attachment refused", append(attrs, "cause", "owner_unavailable")...)
		return seam.AttachmentCoordinate{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Chat is unavailable. Try again when it reconnects."}
	}
	attrs = append(attrs, "endpoint_id", deps.Endpoint.EndpointID)
	coord, err := owner.CurrentSendAttachment(ctx, *deps.Endpoint, id)
	if err != nil {
		cause := string(typedCode(err, seam.CodeRouteUnavailable))
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
			cause = typed.UnderlyingCause.Type
		}
		log.Info("conversation send attachment refused", append(attrs, "cause", cause)...)
		return coord, err
	}
	log.Info("conversation send attachment selected", append(attrs, "attachment_id", coord.AttachmentID,
		"attachment_revision", coord.AttachmentRevision, "cause", "current_open_attachment")...)
	return coord, nil
}
