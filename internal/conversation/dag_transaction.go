package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateWrite only requires a usable store: conversation state is read in
// process.
func (s *Store) validateWrite() error {
	if s == nil {
		return admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	return nil
}

// ReadChildResultTx reads one source-backed observation.
func (s *Store) ReadChildResultTx(ctx context.Context, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	if err := s.validateWrite(); err != nil {
		return seam.ChildResultObservation{}, err
	}
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultObservation{}, err
	}
	return readChildResult(ctx, producer, resultID)
}

// ReadConversationCoordinateTx reads an exact conversation coordinate.
func (s *Store) ReadConversationCoordinateTx(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if err := s.validateWrite(); err != nil {
		return seam.ConversationCoordinate{}, err
	}
	return readCoordinate(ctx, id)
}

// ReadContextSuccessorTx reads a predecessor's recorded rollover so lifecycle
// checks see the chain as the conversation owner holds it.
func (s *Store) ReadContextSuccessorTx(ctx context.Context, predecessorID seam.OpaqueID) (seam.ContextRollover, error) {
	if err := s.validateWrite(); err != nil {
		return seam.ContextRollover{}, err
	}
	command, found, err := joinRolloverByPredecessor(ctx, predecessorID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if !found {
		return seam.ContextRollover{}, nil
	}
	return readContextRollover(ctx, command)
}

// ValidateAttachmentTx validates the exact live attachment.
func (s *Store) ValidateAttachmentTx(ctx context.Context, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	if err := s.validateWrite(); err != nil {
		return seam.ConversationAttachment{}, err
	}
	return validateAttachment(ctx, coordinate.AttachmentID)
}
