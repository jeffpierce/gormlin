package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openAttachmentTx returns the conversation's open attachment to the conversation or
// creates one. Attachments live only in this process.
func openAttachmentTx(_ context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (seam.ConversationAttachment, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, a := range live.attachments {
		if a.ConversationID == conversationID && !a.Closed {
			return *a, nil
		}
	}
	a := &seam.ConversationAttachment{AttachmentID: seam.NewOpaqueID(), Revision: 1, EndpointID: endpoint.EndpointID,
		ConversationID: conversationID}
	live.attachments[a.AttachmentID] = a
	return *a, nil
}

// validateAttachmentTx looks up the live attachment by id.
func validateAttachmentTx(_ context.Context, attachmentID seam.OpaqueID) (seam.ConversationAttachment, error) {
	a, ok := liveAttachmentByID(attachmentID)
	if !ok {
		return a, catalogError(seam.CodeAttachmentStale, "attachment_missing", "The conversation attachment no longer exists in this process.")
	}
	return a, nil
}

func (s *Store) ValidateAttachment(ctx context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	a, err := validateAttachmentTx(ctx, coordinate.AttachmentID)
	if err != nil {
		s.log.Warn("conversation: attachment missing", "module", "conversation", "attachment_id", coordinate.AttachmentID,
			"conversation_id", coordinate.ConversationID, "cause_type", "attachment_validation")
	}
	return a, err
}
