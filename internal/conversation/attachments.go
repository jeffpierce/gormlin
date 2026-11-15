package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openAttachment returns the conversation's open attachment to the conversation or
// creates one. Attachments live only in this process.
func openAttachment(_ context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (seam.ConversationAttachment, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if registered := live.endpoints[endpoint.EndpointID]; registered != nil && (registered.closed || registered.closing) {
		return seam.ConversationAttachment{}, catalogError(seam.CodeAttachmentStale, "endpoint_closing", "This host endpoint is closing; open the conversation on an active host.")
	}
	for _, a := range live.attachments {
		if a.ConversationID == conversationID && a.EndpointID == endpoint.EndpointID && !a.Closed {
			return *a, nil
		}
	}
	a := &seam.ConversationAttachment{AttachmentID: seam.NewOpaqueID(), Revision: 1, EndpointID: endpoint.EndpointID,
		ConversationID: conversationID}
	live.attachments[a.AttachmentID] = a
	return *a, nil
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
