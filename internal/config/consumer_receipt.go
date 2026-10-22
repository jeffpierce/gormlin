package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) savedConsumerResult(ctx context.Context, id seam.OpaqueID) ([]string, bool, error) {
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Close()
	var raw sql.NullString
	if err = tx.QueryRow(ctx, `SELECT consumer_result_json FROM configuration_actions WHERE command_id=?`, id).Scan(&raw); err != nil {
		return nil, false, err
	}
	if !raw.Valid {
		return nil, false, nil
	}
	var result []string
	err = json.Unmarshal([]byte(raw.String), &result)
	return result, true, err
}

func (a *Authority) saveConsumerResult(r seam.ConfigApplyReceipt) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(r.ConsumerErrors)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE configuration_actions SET consumer_result_json=? WHERE command_id=? AND consumer_result_json IS NULL`, string(raw), r.CommandID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
