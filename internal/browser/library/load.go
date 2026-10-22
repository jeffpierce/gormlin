package library

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func loadClosed(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}, out *Snapshot) error {
	rows, err := tx.Query(ctx, `SELECT tab_id,url,title,loading,pinned FROM browser_library_closed_tabs ORDER BY close_order`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tab seam.BrowserTab
		var loading, pinned int
		if err := rows.Scan(&tab.ID, &tab.URL, &tab.Title, &loading, &pinned); err != nil {
			return err
		}
		tab.Loading, tab.Pinned = loading != 0, pinned != 0
		out.Closed = append(out.Closed, tab)
	}
	return rows.Err()
}

func loadHistory(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}, out *Snapshot) error {
	rows, err := tx.Query(ctx, `SELECT entry_id,url,title,observed_at FROM browser_library_history ORDER BY observed_at,entry_id`)
	if err != nil {
		return historyError("read.query", err)
	}
	defer rows.Close()
	for rows.Next() {
		var entry seam.BrowserHistoryEntry
		var stamp string
		if err := rows.Scan(&entry.ID, &entry.URL, &entry.Title, &stamp); err != nil {
			return historyError("read.row", err)
		}
		entry.ObservedAt, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return historyError("read.timestamp", err)
		}
		out.History = append(out.History, entry)
	}
	return historyError("read.rows", rows.Err())
}

func loadBookmarks(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}, out *Snapshot) error {
	rows, err := tx.Query(ctx, `SELECT bookmark_id,url,title,created_at FROM browser_library_bookmarks ORDER BY created_at,bookmark_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mark seam.BrowserBookmark
		var stamp string
		if err := rows.Scan(&mark.ID, &mark.URL, &mark.Title, &stamp); err != nil {
			return err
		}
		mark.CreatedAt, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return err
		}
		out.Bookmarks = append(out.Bookmarks, mark)
	}
	return rows.Err()
}

func loadAnswers(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}, out *Snapshot) error {
	rows, err := tx.Query(ctx, `SELECT answer_id,tab_id,conversation_id,request_id,operation_id,observed_url,state,created_at,updated_at FROM browser_library_answers ORDER BY created_at,answer_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var answer seam.BrowserAnswerReference
		var created, updated string
		if err := rows.Scan(&answer.ID, &answer.TabID, &answer.ConversationID, &answer.RequestID, &answer.OperationID, &answer.ObservedURL, &answer.State, &created, &updated); err != nil {
			return err
		}
		answer.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return err
		}
		answer.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			return err
		}
		out.Answers = append(out.Answers, answer)
	}
	return rows.Err()
}

func loadAnswerCloses(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}, out *Snapshot) error {
	rows, err := tx.Query(ctx, `SELECT answer_id FROM browser_library_answer_closes ORDER BY answer_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		out.ClosedAnswers = append(out.ClosedAnswers, id)
	}
	return rows.Err()
}
