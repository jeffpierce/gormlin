package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadContextCheckpointStatus(ctx context.Context, coord seam.AttachmentCoordinate) (*seam.ContextCheckpointStatus, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if _, err = validateAttachmentTx(ctx, tx, coord); err != nil {
		return nil, err
	}
	var status seam.ContextCheckpointStatus
	var created string
	err = tx.QueryRow(ctx, `SELECT checkpoint_id,covered_generation,covered_working_sequence,
		json_extract(checkpoint_json,'$.estimated_tokens_before'),json_extract(checkpoint_json,'$.estimated_tokens_after'),created_at
		FROM conversation_context_checkpoints WHERE conversation_id=?
		ORDER BY covered_generation DESC,created_at DESC,checkpoint_id DESC LIMIT 1`, string(coord.ConversationID)).Scan(
		&status.ID, &status.CoveredGeneration, &status.CoveredWorkingSequence, &status.EstimatedTokensBefore, &status.EstimatedTokensAfter, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	status.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return nil, err
	}
	return &status, nil
}
