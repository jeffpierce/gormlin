package library

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Snapshot struct {
	Tabs      []seam.BrowserTab
	Closed    []seam.BrowserTab
	ActiveID  string
	History   []seam.BrowserHistoryEntry
	Bookmarks []seam.BrowserBookmark
	Answers   []seam.BrowserAnswerReference
	// HistoryReadError does not invalidate the independently loaded session.
	HistoryReadError error
	ClosedAnswers    []string
}

type Store struct{ ledger *ledger.Ledger }

func NewStore(l *ledger.Ledger) *Store { return &Store{ledger: l} }

func (s *Store) Load(ctx context.Context) (Snapshot, error) {
	if s == nil || s.ledger == nil {
		return Snapshot{}, fmt.Errorf("browser library: store unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Close()
	var out Snapshot
	if err := tx.QueryRow(ctx, `SELECT active_tab_id FROM browser_library_meta WHERE singleton=1`).Scan(&out.ActiveID); err != nil {
		return Snapshot{}, err
	}
	rows, err := tx.Query(ctx, `SELECT tab_id,url,title,loading,pinned FROM browser_library_tabs ORDER BY tab_order`)
	if err != nil {
		return Snapshot{}, err
	}
	for rows.Next() {
		var tab seam.BrowserTab
		var loading, pinned int
		if err := rows.Scan(&tab.ID, &tab.URL, &tab.Title, &loading, &pinned); err != nil {
			rows.Close()
			return Snapshot{}, err
		}
		tab.Loading, tab.Pinned = loading != 0, pinned != 0
		out.Tabs = append(out.Tabs, tab)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Snapshot{}, err
	}
	rows.Close()
	if err := loadClosed(ctx, tx, &out); err != nil {
		return Snapshot{}, err
	}
	if err := loadHistory(ctx, tx, &out); err != nil {
		out.History, out.HistoryReadError = nil, err
	}
	if err := loadBookmarks(ctx, tx, &out); err != nil {
		return Snapshot{}, err
	}
	if err := loadAnswers(ctx, tx, &out); err != nil {
		return Snapshot{}, err
	}
	if err := loadAnswerCloses(ctx, tx, &out); err != nil {
		return Snapshot{}, err
	}
	return out, nil
}

// SaveSession persists tabs, bookmarks and answer references independently of
// history. Call SaveHistory separately and report its failure on history status.
func (s *Store) SaveSession(ctx context.Context, snapshot Snapshot) error {
	if s == nil || s.ledger == nil {
		return fmt.Errorf("browser library: store unavailable")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`DELETE FROM browser_library_tabs`, `DELETE FROM browser_library_closed_tabs`,
		`DELETE FROM browser_library_bookmarks`,
		`DELETE FROM browser_library_answers`,
	} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return err
		}
	}
	for order, tab := range snapshot.Tabs {
		if tab.ID == "" {
			return fmt.Errorf("browser library: tab %d has no id", order)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO browser_library_tabs VALUES(?,?,?,?,?,?)`, tab.ID, order, tab.URL, tab.Title, boolInt(tab.Loading), boolInt(tab.Pinned)); err != nil {
			return err
		}
	}
	for order, tab := range snapshot.Closed {
		if tab.ID == "" {
			return fmt.Errorf("browser library: closed tab %d has no id", order)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO browser_library_closed_tabs VALUES(?,?,?,?,?,?)`, order, tab.ID, tab.URL, tab.Title, boolInt(tab.Loading), boolInt(tab.Pinned)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE browser_library_meta SET active_tab_id=? WHERE singleton=1`, snapshot.ActiveID); err != nil {
		return err
	}
	for _, mark := range snapshot.Bookmarks {
		if mark.ID == "" || mark.URL == "" || mark.CreatedAt.IsZero() {
			return fmt.Errorf("browser library: invalid bookmark")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO browser_library_bookmarks VALUES(?,?,?,?)`, mark.ID, mark.URL, mark.Title, mark.CreatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	for _, id := range snapshot.ClosedAnswers {
		if id == "" {
			return fmt.Errorf("browser library: empty answer close id")
		}
		if _, err := tx.Exec(ctx, `INSERT OR IGNORE INTO browser_library_answer_closes(answer_id) VALUES(?)`, id); err != nil {
			return err
		}
	}
	for _, answer := range snapshot.Answers {
		if answer.ID == "" || answer.TabID == "" || answer.ConversationID == "" || answer.RequestID == "" || answer.OperationID == "" || answer.ObservedURL == "" || answer.State == "" || answer.CreatedAt.IsZero() || answer.UpdatedAt.IsZero() {
			return fmt.Errorf("browser library: invalid answer reference")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO browser_library_answers SELECT ?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM browser_library_answer_closes WHERE answer_id=?)`, answer.ID, answer.TabID, answer.ConversationID, answer.RequestID, answer.OperationID, answer.ObservedURL, answer.State, answer.CreatedAt.UTC().Format(time.RFC3339Nano), answer.UpdatedAt.UTC().Format(time.RFC3339Nano), answer.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
