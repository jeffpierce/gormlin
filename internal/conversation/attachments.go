package conversation

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachmentColumns and scanAttachment remain only because files outside this
// leaf still reference them; wave C deletes them with their last caller.
const attachmentColumns = `attachment_id,attachment_revision,endpoint_id,endpoint_generation,conversation_id,acknowledged_sequence,closed`

func scanAttachment(row *sql.Row) (seam.ConversationAttachment, error) {
	var a seam.ConversationAttachment
	err := row.Scan(&a.AttachmentID, &a.Revision, &a.EndpointID, &a.EndpointGeneration, &a.ConversationID, &a.AcknowledgedSequence, &a.Closed)
	return a, err
}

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
		EndpointGeneration: endpoint.Generation, ConversationID: conversationID}
	live.attachments[a.AttachmentID] = a
	return *a, nil
}

// validateAttachmentTx looks up the live attachment by id.
func validateAttachmentTx(_ context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	a, ok := liveAttachmentByID(coordinate.AttachmentID)
	if !ok {
		return a, catalogError(seam.CodeAttachmentStale, "attachment_missing", "The conversation attachment no longer exists in this process.")
	}
	return a, nil
}

func (s *Store) ValidateAttachment(ctx context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	a, err := validateAttachmentTx(ctx, coordinate)
	if err != nil {
		s.log.Warn("conversation: attachment missing", "module", "conversation", "attachment_id", coordinate.AttachmentID,
			"conversation_id", coordinate.ConversationID, "cause_type", "attachment_validation")
	}
	return a, err
}
