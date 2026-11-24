package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openAttachment returns the conversation's open attachment to the conversation or
// creates one. Attachments live only in this process. An endpoint that is
// closing still gets its attachment (the close in progress closes it with the
// rest); an endpoint already closed gets it already closed, because no window
// is behind it to close it later.
func openAttachment(_ context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (seam.ConversationAttachment, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, a := range live.attachments {
		if a.ConversationID == conversationID && a.EndpointID == endpoint.EndpointID && !a.Closed {
			return *a, nil
		}
	}
	a := newAttachmentLocked(endpoint.EndpointID, conversationID)
	if registered := live.endpoints[endpoint.EndpointID]; registered != nil && (registered.closed || registered.closing) {
		a.Closed = registered.closed
		slog.Debug("attachment opened on a closing endpoint", "module", "conversation", "endpoint_id", endpoint.EndpointID,
			"conversation_id", conversationID, "attachment_id", a.AttachmentID, "endpoint_closed", registered.closed,
			"decision", "open_attachment", "cause", "endpoint_closing")
	}
	live.attachments[a.AttachmentID] = a
	return *a, nil
}

func newAttachmentLocked(endpointID, conversationID seam.OpaqueID) *seam.ConversationAttachment {
	id := seam.NewOpaqueID()
	for live.attachments[id] != nil {
		id = seam.NewOpaqueID()
	}
	return &seam.ConversationAttachment{AttachmentID: id, Revision: 1, EndpointID: endpointID, ConversationID: conversationID}
}

// CurrentSendAttachment resolves the attachment opened by the host for this
// exact endpoint and conversation. A send does not reopen a detached chat.
func (s *Store) CurrentSendAttachment(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (seam.AttachmentCoordinate, error) {
	if id == "" {
		return seam.AttachmentCoordinate{}, catalogError(seam.CodeConversationMissing, "conversation_missing", "Choose a conversation before sending.")
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	if _, err := selectionForEndpointLocked(ctx, endpoint); err != nil {
		if ctx.Err() != nil {
			return seam.AttachmentCoordinate{}, ctx.Err()
		}
		return seam.AttachmentCoordinate{}, catalogError(seam.CodeAttachmentStale, "endpoint_unavailable_or_mismatched", "This chat window is closed or unavailable.")
	}
	for _, a := range live.attachments {
		if a.EndpointID == endpoint.EndpointID && a.ConversationID == id && !a.Closed {
			return seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: id, AttachmentID: a.AttachmentID, AttachmentRevision: a.Revision}, nil
		}
	}
	return seam.AttachmentCoordinate{}, catalogError(seam.CodeAttachmentStale, "conversation_not_open_here", "This conversation is closed or unavailable in this chat window.")
}

// validateAttachment looks up the live attachment by id.
func validateAttachment(_ context.Context, attachmentID seam.OpaqueID) (seam.ConversationAttachment, error) {
	a, ok := liveAttachmentByID(attachmentID)
	if !ok {
		return a, catalogError(seam.CodeAttachmentStale, "attachment_missing", "The conversation attachment no longer exists in this process.")
	}
	return a, nil
}

func (s *Store) ValidateAttachment(ctx context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	a, err := validateAttachment(ctx, coordinate.AttachmentID)
	if err != nil {
		s.log.Info("conversation: attachment missing", "module", "conversation", "receipt", true, "effect", "the attachment check is refused and the caller sees why", "attachment_id", coordinate.AttachmentID,
			"conversation_id", coordinate.ConversationID, "cause_type", "attachment_validation")
	}
	return a, err
}
