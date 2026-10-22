package ledger

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestTransactionWrappers(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T, *sql.DB)
	}{
		{name: "write round trip and commit idempotency", run: testWriteRoundTrip},
		{name: "rollback discards", run: testWriteRollback},
		{name: "read close rolls back", run: testReadClose},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openTransactionTestDB(t)
			tt.run(t, db)
		})
	}
}

func openTransactionTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testWriteRoundTrip(t *testing.T, db *sql.DB) {
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE values_table (value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	raw, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var logOutput bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logOutput, nil))
	tx := newWriteTx(raw, log)
	if _, err := tx.Exec(ctx, `INSERT INTO values_table(value) VALUES (?)`, "round trip"); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `SELECT value FROM values_table`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("query returned no rows")
	}
	var fromQuery string
	if err := rows.Scan(&fromQuery); err != nil {
		t.Fatal(err)
	}
	if fromQuery != "round trip" {
		t.Fatalf("query value = %q, want %q", fromQuery, "round trip")
	}
	var fromQueryRow string
	if err := tx.QueryRow(ctx, `SELECT value FROM values_table`).Scan(&fromQueryRow); err != nil {
		t.Fatal(err)
	}
	if fromQueryRow != "round trip" {
		t.Fatalf("query-row value = %q, want %q", fromQueryRow, "round trip")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var done *TxDoneError
	if err := tx.Commit(); !errors.As(err, &done) {
		t.Fatalf("second commit error = %v, want *TxDoneError", err)
	}
	if !strings.Contains(logOutput.String(), "module=ledger") ||
		!strings.Contains(logOutput.String(), "held_duration=") {
		t.Fatalf("commit log = %q, want module and held duration", logOutput.String())
	}
	t.Logf("observed commit log: %s", strings.TrimSpace(logOutput.String()))
}

func testWriteRollback(t *testing.T, db *sql.DB) {
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE values_table (value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	raw, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tx := newWriteTx(raw, nil)
	if _, err := tx.Exec(ctx, `INSERT INTO values_table(value) VALUES (?)`, "discard me"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var done *TxDoneError
	if err := tx.Rollback(); !errors.As(err, &done) {
		t.Fatalf("second rollback error = %v, want *TxDoneError", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM values_table`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("row count after rollback = %d, want 0", count)
	}
}

func testReadClose(t *testing.T, db *sql.DB) {
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE values_table (value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	raw, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tx := newReadTx(raw)
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM values_table`).Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Close(); err != nil {
		t.Fatal(err)
	}
	var done *TxDoneError
	if err := tx.Close(); !errors.As(err, &done) {
		t.Fatalf("second close error = %v, want *TxDoneError", err)
	}
}
