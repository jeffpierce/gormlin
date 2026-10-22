package ownership

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	ledger.Register(ledger.Migration{Version: 13, Name: "browser-ownership-receipts", SQL: []string{
		`CREATE TABLE browser_ownership_settings (singleton INTEGER PRIMARY KEY CHECK(singleton=1), auto_acquire INTEGER NOT NULL, eligible_after TEXT NOT NULL)`,
		`INSERT INTO browser_ownership_settings VALUES(1,1,'')`,
		`CREATE TABLE browser_ownership_receipts (receipt_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL UNIQUE, parent_operation_id TEXT NOT NULL, target_id TEXT NOT NULL, generation INTEGER NOT NULL, cause TEXT NOT NULL, created_at TEXT NOT NULL, payload_json TEXT NOT NULL)`,
	}})
}

type Store struct{ ledger *ledger.Ledger }

func NewStore(l *ledger.Ledger) *Store { return &Store{ledger: l} }

func (s *Store) Settings(ctx context.Context) (bool, time.Time, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return false, time.Time{}, err
	}
	defer tx.Close()
	var enabled int
	var stamp string
	err = tx.QueryRow(ctx, `SELECT auto_acquire,eligible_after FROM browser_ownership_settings WHERE singleton=1`).Scan(&enabled, &stamp)
	if err != nil {
		return false, time.Time{}, err
	}
	var at time.Time
	if stamp != "" {
		at, err = time.Parse(time.RFC3339Nano, stamp)
	}
	return enabled == 1, at, err
}

func (s *Store) Record(ctx context.Context, r seam.BrowserOwnershipReceipt, auto bool, after time.Time, updateSettings bool) error {
	if r.ReceiptID == "" || r.OperationID == "" || r.TargetID == "" || r.Generation == 0 || r.CreatedAt.IsZero() {
		return fmt.Errorf("browser ownership: invalid receipt")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) > 32768 {
		return fmt.Errorf("browser ownership: oversized receipt")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO browser_ownership_receipts VALUES(?,?,?,?,?,?,?,?)`, string(r.ReceiptID), string(r.OperationID), string(r.ParentOperationID), r.TargetID, r.Generation, r.Cause, r.CreatedAt.Format(time.RFC3339Nano), string(raw))
	if err != nil {
		return err
	}
	stamp := ""
	if !after.IsZero() {
		stamp = after.Format(time.RFC3339Nano)
	}
	if updateSettings {
		_, err = tx.Exec(ctx, `UPDATE browser_ownership_settings SET auto_acquire=?,eligible_after=? WHERE singleton=1`, auto, stamp)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
