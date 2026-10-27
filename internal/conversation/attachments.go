package conversation

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/ledger"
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

// openAttachmentTx returns the endpoint's open attachment to the conversation or
// creates one. Attachments live only in this process.
func openAttachmentTx(_ context.Context, _ *ledger.WriteTx, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (seam.ConversationAttachment, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, a := range live.attachments {
		if a.EndpointID == endpoint.EndpointID && a.EndpointGeneration == endpoint.Generation && a.ConversationID == conversationID && !a.Closed {
			return *a, nil
		}
	}
	a := &seam.ConversationAttachment{AttachmentID: seam.NewOpaqueID(), Revision: 1, EndpointID: endpoint.EndpointID,
		EndpointGeneration: endpoint.Generation, ConversationID: conversationID}
	live.attachments[a.AttachmentID] = a
	return *a, nil
}

// validateAttachmentTx checks the exact attachment coordinate. Endpoint
// authority is stamped by host ingress, never page data.
func validateAttachmentTx(ctx context.Context, q catalogReader, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	var a seam.ConversationAttachment
	if err := requireEndpointTx(ctx, q, coordinate.Endpoint); err != nil {
		return a, err
	}
	a, ok := liveAttachmentByID(coordinate.AttachmentID)
	if !ok || a.Closed || a.Revision != coordinate.AttachmentRevision ||
		a.EndpointID != coordinate.Endpoint.EndpointID || a.EndpointGeneration != coordinate.Endpoint.Generation || a.ConversationID != coordinate.ConversationID {
		return a, catalogError(seam.CodeAttachmentStale, "attachment_mismatch", "The exact conversation attachment is closed or has changed.")
	}
	return a, nil
}

func (s *Store) ValidateAttachment(ctx context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	a, err := validateAttachmentTx(ctx, nil, coordinate)
	if err != nil {
		s.log.Warn("conversation: attachment refused", "module", "conversation", "attachment_id", coordinate.AttachmentID,
			"attachment_revision", coordinate.AttachmentRevision, "endpoint_id", coordinate.Endpoint.EndpointID,
			"conversation_id", coordinate.ConversationID, "cause_type", "attachment_validation")
	}
	return a, err
}
