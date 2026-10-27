package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateWriteTx only requires a usable store: the transaction parameters of
// the DAG-facing reads below are retained for callers, but conversation state
// is read in process.
func (s *Store) validateWriteTx(_ *ledger.WriteTx) error {
	if s == nil {
		return admissionProtocol("transaction_owner", "The conversation store is unavailable.")
	}
	return nil
}

// ReadChildResultTx reads one source-backed observation.
func (s *Store) ReadChildResultTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ChildResultObservation{}, err
	}
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultObservation{}, err
	}
	return readChildResultTx(ctx, nil, producer, resultID)
}

// ReadConversationCoordinateTx reads an exact conversation coordinate.
func (s *Store) ReadConversationCoordinateTx(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ConversationCoordinate{}, err
	}
	return coordinateTx(ctx, nil, id)
}

// ReadContextSuccessorTx reads a predecessor's recorded rollover so lifecycle
// checks see the chain as the conversation owner holds it.
func (s *Store) ReadContextSuccessorTx(ctx context.Context, tx *ledger.WriteTx, predecessorID seam.OpaqueID) (seam.ContextRollover, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ContextRollover{}, err
	}
	command, found, err := joinRolloverByPredecessor(ctx, predecessorID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if !found {
		return seam.ContextRollover{}, nil
	}
	return readContextRolloverTx(ctx, nil, command)
}

// ValidateAttachmentTx validates the exact live attachment.
func (s *Store) ValidateAttachmentTx(ctx context.Context, tx *ledger.WriteTx, coordinate seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	if err := s.validateWriteTx(tx); err != nil {
		return seam.ConversationAttachment{}, err
	}
	return validateAttachmentTx(ctx, nil, coordinate)
}

// ValidateEndpointTx validates the exact live endpoint.
func (s *Store) ValidateEndpointTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint) error {
	if err := s.validateWriteTx(tx); err != nil {
		return err
	}
	return requireEndpointTx(ctx, nil, endpoint)
}

// ValidateEndpointReadTx validates an endpoint for a caller that holds a read snapshot.
func (s *Store) ValidateEndpointReadTx(ctx context.Context, _ *ledger.ReadTx, endpoint seam.SurfaceEndpoint) error {
	if s == nil {
		return admissionProtocol("transaction_owner", "The conversation store is unavailable.")
	}
	return requireEndpointTx(ctx, nil, endpoint)
}
