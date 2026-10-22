package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) SaveNativeContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget, cp seam.NativeContextCheckpoint) error {
	if s == nil || s.ledger == nil {
		return errors.New("conversation: native context checkpoint store is unavailable")
	}
	if !boundedIdentity(string(cp.ID), 512) || !boundedIdentity(string(cp.SourceReceiptID), 512) ||
		!boundedIdentity(string(cp.CreatedByOperationID), 512) || target.Generation < 0 {
		return admissionProtocol("native_context_checkpoint_identity", "The native checkpoint identity is invalid.")
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("conversation: encode native context checkpoint: %w", err)
	}
	if len(raw) > maxNativeContextCheckpointJSON {
		return admissionProtocol("native_context_checkpoint_bound", "The native checkpoint exceeds its storage bound.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous string
	err = tx.QueryRow(ctx, `SELECT checkpoint_json FROM conversation_native_context_checkpoints WHERE checkpoint_id=?`, string(cp.ID)).Scan(&previous)
	if err == nil {
		if previous != string(raw) {
			return admissionConflict("native_context_checkpoint_id_reused", "The checkpoint identity already names different immutable content.")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = validateCheckpointTarget(ctx, tx, target, true); err != nil {
		return err
	}
	if err = validateNativeContextCheckpoint(ctx, tx, target, cp, true); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_native_context_checkpoints(
		checkpoint_id,conversation_id,head_id,generation,created_by_operation_id,source_receipt_id,checkpoint_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, string(cp.ID), string(cp.ConversationID), string(cp.HeadID), cp.Generation,
		string(cp.CreatedByOperationID), string(cp.SourceReceiptID), string(raw), cp.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"))
	if err != nil {
		return fmt.Errorf("conversation: save native context checkpoint: %w", err)
	}
	return tx.Commit()
}

var _ seam.NativeContextCheckpointStore = (*Store)(nil)
