package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadContextPredecessor(ctx context.Context, successorID seam.OpaqueID) (seam.ContextRollover, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	defer tx.Close()
	var id seam.OpaqueID
	err = tx.QueryRow(ctx, `SELECT command_id FROM conversation_context_bootstraps WHERE successor_conversation_id=?`, string(successorID)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.ContextRollover{}, nil
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	return readContextRolloverTx(ctx, tx, id)
}
