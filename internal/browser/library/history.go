package library

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) LoadHistory(ctx context.Context) ([]seam.BrowserHistoryEntry, error) {
	if s == nil || s.ledger == nil {
		return nil, fmt.Errorf("browser history: store unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, historyError("read.begin", err)
	}
	defer tx.Close()
	var snapshot Snapshot
	if err := loadHistory(ctx, tx, &snapshot); err != nil {
		return nil, err
	}
	return snapshot.History, nil
}

// SaveHistory never deletes rows absent from a caller's snapshot. A failed read
// cannot authorize replacing unseen durable history with a partial/empty list.
func (s *Store) SaveHistory(ctx context.Context, entries []seam.BrowserHistoryEntry) error {
	if s == nil || s.ledger == nil {
		return fmt.Errorf("browser history: store unavailable")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return historyError("write.begin", err)
	}
	defer tx.Rollback()
	for _, entry := range entries {
		if entry.ID == "" || entry.URL == "" || entry.ObservedAt.IsZero() {
			return fmt.Errorf("browser history: invalid observed identity")
		}
		result, err := tx.Exec(ctx, `INSERT INTO browser_library_history(entry_id,url,title,observed_at) VALUES(?,?,?,?)
			ON CONFLICT(entry_id) DO UPDATE SET title=excluded.title
			WHERE browser_library_history.url=excluded.url AND browser_library_history.observed_at=excluded.observed_at`,
			entry.ID, entry.URL, entry.Title, entry.ObservedAt.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return historyError("write.row", err)
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("browser history: observed identity conflict")
		}
	}
	return historyError("write.commit", tx.Commit())
}
