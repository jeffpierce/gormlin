package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadNativeContextCheckpointStatus(ctx context.Context, coord seam.AttachmentCoordinate) (*seam.NativeContextCheckpointStatus, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if _, err = validateAttachmentTx(ctx, tx, coord); err != nil {
		return nil, err
	}
	var status seam.NativeContextCheckpointStatus
	var observed string
	err = tx.QueryRow(ctx, `SELECT checkpoint_id,generation,
		json_extract(checkpoint_json,'$.observation.session.provider_session_id'),
		json_extract(checkpoint_json,'$.observation.session.provider_turn_id'),
		json_extract(checkpoint_json,'$.observation.item_id'),
		json_extract(checkpoint_json,'$.observation.observed_at')
		FROM conversation_native_context_checkpoints WHERE conversation_id=?
		ORDER BY created_at DESC,checkpoint_id DESC LIMIT 1`, string(coord.ConversationID)).Scan(
		&status.ID, &status.Generation, &status.ProviderSessionID, &status.ProviderTurnID, &status.ItemID, &observed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	status.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
	if err != nil {
		return nil, err
	}
	return &status, nil
}
