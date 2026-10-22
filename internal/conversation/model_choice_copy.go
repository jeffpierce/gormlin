package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type copiedModelChoice struct {
	revision int64
}

// copyModelChoiceTx copies only a parent-owned saved selection. A projected
// default or last-used route remains governed by the child's current host
// precedence. The saved row's effort, revision and timestamp stay exact.
func copyModelChoiceTx(ctx context.Context, tx *ledger.WriteTx, parent, child seam.OpaqueID) (*copiedModelChoice, error) {
	var raw, effort, updatedAt string
	var revision int64
	err := tx.QueryRow(ctx, `SELECT choice_json,effort,revision,updated_at
		FROM conversation_model_choices WHERE conversation_id=?`, string(parent)).Scan(&raw, &effort, &revision, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_model_choices(conversation_id,choice_json,effort,revision,updated_at)
		VALUES(?,?,?,?,?)`, string(child), raw, effort, revision, updatedAt)
	if err != nil {
		return nil, err
	}
	return &copiedModelChoice{revision: revision}, nil
}
