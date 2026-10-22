package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const attachmentColumns = `attachment_id,attachment_revision,endpoint_id,endpoint_generation,conversation_id,acknowledged_sequence,closed`

func scanAttachment(row *sql.Row) (seam.ConversationAttachment, error) {
	var a seam.ConversationAttachment
	err := row.Scan(&a.AttachmentID, &a.Revision, &a.EndpointID, &a.EndpointGeneration, &a.ConversationID, &a.AcknowledgedSequence, &a.Closed)
	return a, err
}

func openAttachmentTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (seam.ConversationAttachment, error) {
	a, err := scanAttachment(tx.QueryRow(ctx, `SELECT `+attachmentColumns+` FROM conversation_attachments
		WHERE endpoint_id=? AND endpoint_generation=? AND conversation_id=? AND closed=0`, string(endpoint.EndpointID), endpoint.Generation, string(conversationID)))
	if err == nil {
		return a, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return a, err
	}
	a = seam.ConversationAttachment{AttachmentID: seam.NewOpaqueID(), Revision: 1, EndpointID: endpoint.EndpointID,
		EndpointGeneration: endpoint.Generation, ConversationID: conversationID}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_attachments(attachment_id,attachment_revision,endpoint_id,endpoint_generation,conversation_id,acknowledged_sequence,closed,created_at)
		VALUES(?,1,?,?,?,0,0,?)`, string(a.AttachmentID), string(a.EndpointID), a.EndpointGeneration, string(conversationID), time.Now().UTC().Format(time.RFC3339Nano))
	if err == nil {
		// These are new delivery intents for this new attachment, not invented
		// historical acknowledgements or claims of delivery to an old endpoint.
		// Only frames hydration actually replays (unsettled operations) are
		// owed to it; a completed operation reaches the new attachment as its
		// committed transcript pair, so copying one row per historical frame
		// grew the journal on every attach without delivering anything.
		_, err = tx.Exec(ctx, `INSERT INTO frame_deliveries(attachment_id,frame_id)
			SELECT ?,f.frame_id FROM conversation_frames f WHERE f.conversation_id=? AND f.schema_version<>?
			AND f.event_key<>'host-sent-keyframe'
			AND NOT EXISTS(SELECT 1 FROM operations o WHERE o.operation_id=f.operation_id AND o.state='completed')
			AND NOT EXISTS(SELECT 1 FROM dispatch_intents d WHERE d.operation_id=f.operation_id AND d.state='recovered_completed')`,
			a.AttachmentID, conversationID, seam.SchemaHostPromptMetadata)
	}
	return a, err
}

// validateAttachmentTx composes with dispatch admission/hydration in the same
// ledger snapshot. Endpoint authority is stamped by host ingress, never page data.
func validateAttachmentTx(ctx context.Context, q catalogReader, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	var a seam.ConversationAttachment
	if err := requireEndpointTx(ctx, q, coordinate.Endpoint); err != nil {
		return a, err
	}
	a, err := scanAttachment(q.QueryRow(ctx, `SELECT `+attachmentColumns+` FROM conversation_attachments WHERE attachment_id=?`, string(coordinate.AttachmentID)))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (a.Closed || a.Revision != coordinate.AttachmentRevision ||
		a.EndpointID != coordinate.Endpoint.EndpointID || a.EndpointGeneration != coordinate.Endpoint.Generation || a.ConversationID != coordinate.ConversationID)) {
		return a, catalogError(seam.CodeAttachmentStale, "attachment_mismatch", "The exact conversation attachment is closed or has changed.")
	}
	return a, err
}

func (s *Store) ValidateAttachment(ctx context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationAttachment{}, err
	}
	defer tx.Close()
	a, err := validateAttachmentTx(ctx, tx, coordinate)
	if err != nil {
		s.log.Warn("conversation: attachment refused", "module", "conversation", "attachment_id", coordinate.AttachmentID,
			"attachment_revision", coordinate.AttachmentRevision, "endpoint_id", coordinate.Endpoint.EndpointID,
			"conversation_id", coordinate.ConversationID, "cause_type", "attachment_validation")
	}
	return a, err
}
