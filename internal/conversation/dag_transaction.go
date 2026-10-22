package conversation

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) validateWriteTx(tx *ledger.WriteTx) error {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return admissionProtocol("transaction_owner", "The conversation transaction does not belong to this store.")
	}
	return nil
}

// ReadChildResultTx reads one source-backed observation from a caller-owned writer.
// It never opens, commits, or rolls back a transaction.
func (s *Store) ReadChildResultTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ChildResultObservation{}, err
	}
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultObservation{}, err
	}
	return readChildResultTx(ctx, tx, producer, resultID)
}

// ReadConversationCoordinateTx reads an exact conversation coordinate in the caller's writer.
func (s *Store) ReadConversationCoordinateTx(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ConversationCoordinate{}, err
	}
	return coordinateTx(ctx, tx, id)
}

// ReadContextSuccessorTx reads a predecessor's recorded rollover from the
// caller's writer so lifecycle checks see an atomic chain with inbox movement.
func (s *Store) ReadContextSuccessorTx(ctx context.Context, tx *ledger.WriteTx, predecessorID seam.OpaqueID) (seam.ContextRollover, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ContextRollover{}, err
	}
	var command string
	err := tx.QueryRow(ctx, "SELECT command_id FROM conversation_context_rollovers WHERE predecessor_conversation_id=?", string(predecessorID)).Scan(&command)
	if err == sql.ErrNoRows {
		return seam.ContextRollover{}, nil
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	return readContextRolloverTx(ctx, tx, seam.OpaqueID(command))
}

// ValidateAttachmentTx validates the exact live attachment in the caller's writer.
func (s *Store) ValidateAttachmentTx(ctx context.Context, tx *ledger.WriteTx, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ConversationAttachment{}, err
	}
	return validateAttachmentTx(ctx, tx, coordinate)
}

// ValidateEndpointTx validates the exact live endpoint in the caller's writer.
func (s *Store) ValidateEndpointTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint) error {
	if err := s.validateWriteTx(tx); err != nil {
		return err
	}
	return requireEndpointTx(ctx, tx, endpoint)
}

// ValidateEndpointReadTx validates an endpoint against a caller-owned read snapshot.
func (s *Store) ValidateEndpointReadTx(ctx context.Context, tx *ledger.ReadTx, endpoint seam.SurfaceEndpoint) error {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return admissionProtocol("transaction_owner", "The conversation read transaction does not belong to this store.")
	}
	return requireEndpointTx(ctx, tx, endpoint)
}
