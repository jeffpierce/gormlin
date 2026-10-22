package conversation

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RecordContextRolloverCause(ctx context.Context, commandID seam.OpaqueID, cause string) error {
	if len(cause) > 2048 {
		cause = cause[:2048]
	}
	cause = strings.ToValidUTF8(cause, "")
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `UPDATE conversation_context_rollovers SET cause=?,updated_at=? WHERE command_id=? AND phase IN ('started','handoff_ready')`, cause, time.Now().UTC().Format(time.RFC3339Nano), string(commandID))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// retainRolloverFailure leaves the durable intent pending and records why the
// current commit attempt could not proceed. The caller returns the original
// typed error; recovery can inspect Cause and retry after the stated condition
// changes.
func retainRolloverFailure(ctx context.Context, tx *ledger.WriteTx, commandID seam.OpaqueID, cause error) error {
	if cause == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE conversation_context_rollovers SET cause=?,updated_at=? WHERE command_id=? AND phase='handoff_ready'`, cause.Error(), time.Now().UTC().Format(time.RFC3339Nano), string(commandID)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return cause
}
