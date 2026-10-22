package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadAcceptedToolCaller uses the same accepted-operation and durable
// tool.started evidence as live controls. A GUI attachment is not authority for
// an already accepted agent call, including a work-origin caller.
func (s *Store) ReadAcceptedToolCaller(ctx context.Context, actor seam.LiveControlActor) (seam.Accepted, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.Accepted{}, err
	}
	defer tx.Close()
	return s.readAcceptedToolCaller(ctx, tx, actor)
}

func (s *Store) ReadAcceptedToolCallerTx(ctx context.Context, tx *ledger.WriteTx, actor seam.LiveControlActor) (seam.Accepted, error) {
	if tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.Accepted{}, admissionProtocol("accepted_tool_transaction", "The accepted tool caller requires its conversation ledger transaction.")
	}
	return s.readAcceptedToolCaller(ctx, tx, actor)
}

func (s *Store) readAcceptedToolCaller(ctx context.Context, q catalogReader, actor seam.LiveControlActor) (seam.Accepted, error) {
	if actor.Endpoint != nil || actor.OperationID == "" {
		return seam.Accepted{}, admissionProtocol("accepted_tool_actor", "An accepted agent operation is required.")
	}
	if err := validateLiveControlActorReadTx(ctx, q, actor); err != nil {
		return seam.Accepted{}, err
	}
	accepted, _, err := readAcceptedDispatch(ctx, q, actor.OperationID)
	return accepted, err
}
