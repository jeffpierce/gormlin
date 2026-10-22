package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) LoadNativeContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget, sourceReceiptID seam.OpaqueID) (*seam.NativeContextCheckpoint, error) {
	if s == nil || s.ledger == nil {
		return nil, errors.New("conversation: native context checkpoint store is unavailable")
	}
	if sourceReceiptID == "" || !boundedIdentity(string(sourceReceiptID), 512) {
		return nil, admissionProtocol("native_context_checkpoint_source", "The native checkpoint source receipt identity is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if err = validateCheckpointTarget(ctx, tx, target, false); err != nil {
		return nil, err
	}
	var id, conversation, head, creator, source, created, raw string
	var generation int
	err = tx.QueryRow(ctx, `SELECT checkpoint_id,conversation_id,head_id,generation,created_by_operation_id,source_receipt_id,checkpoint_json,created_at
		FROM conversation_native_context_checkpoints WHERE conversation_id=? AND head_id=? AND generation=? AND source_receipt_id=?
		ORDER BY created_at DESC,checkpoint_id DESC LIMIT 1`, string(target.ConversationID), string(target.HeadID), target.Generation, string(sourceReceiptID)).
		Scan(&id, &conversation, &head, &generation, &creator, &source, &raw, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > maxNativeContextCheckpointJSON {
		return nil, admissionProtocol("native_context_checkpoint_storage_bound", "The native checkpoint exceeds its storage bound.")
	}
	var cp seam.NativeContextCheckpoint
	if json.Unmarshal([]byte(raw), &cp) != nil || cp.ID != seam.OpaqueID(id) || cp.ConversationID != seam.OpaqueID(conversation) ||
		cp.HeadID != seam.OpaqueID(head) || cp.Generation != generation || cp.CreatedByOperationID != seam.OpaqueID(creator) ||
		cp.SourceReceiptID != seam.OpaqueID(source) || cp.CreatedAt.IsZero() || cp.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00") != created {
		return nil, admissionProtocol("native_context_checkpoint_integrity", "The native checkpoint does not match its immutable index.")
	}
	if err = validateNativeContextCheckpoint(ctx, tx, target, cp, false); err != nil {
		return nil, err
	}
	return &cp, nil
}
