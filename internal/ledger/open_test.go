package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var testUUIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestOpenCreateReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "gormlin-ledger.db")
	var createLog strings.Builder
	created, err := Open(context.Background(), path, slog.New(slog.NewTextHandler(&createLog, nil)))
	if err != nil {
		t.Fatalf("Open(create) error = %v", err)
	}
	identity := created.Identity()
	if created.Path() != path {
		t.Fatalf("Path() = %q, want %q", created.Path(), path)
	}
	if !testUUIDPattern.MatchString(identity) {
		t.Fatalf("Identity() = %q, want UUID v4", identity)
	}
	assertReceiptFields(t, createLog.String(), []receiptField{
		{"module", "module=ledger"},
		{"receipt", "receipt=true"},
		{"identity", "identity=" + identity},
		{"journal mode", "journal_mode=wal"},
		{"SQLite version", "sqlite_version="},
		{"application ID", fmt.Sprintf("application_id=%d", openApplicationID)},
		{"created", "created=true"},
		{"opened", "opened=false"},
	})
	t.Logf("create receipt: %s", strings.TrimSpace(createLog.String()))
	if err := created.Close(); err != nil {
		t.Fatalf("Close(create) error = %v", err)
	}

	var reopenLog strings.Builder
	reopened, err := Open(context.Background(), path, slog.New(slog.NewTextHandler(&reopenLog, nil)))
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	if reopened.Identity() != identity {
		t.Fatalf("reopened Identity() = %q, want %q", reopened.Identity(), identity)
	}
	assertReceiptFields(t, reopenLog.String(), []receiptField{
		{"module", "module=ledger"},
		{"receipt", "receipt=true"},
		{"identity", "identity=" + identity},
		{"journal mode", "journal_mode=wal"},
		{"SQLite version", "sqlite_version="},
		{"application ID", fmt.Sprintf("application_id=%d", openApplicationID)},
		{"created", "created=false"},
		{"opened", "opened=true"},
	})
	t.Logf("reopen receipt: %s", strings.TrimSpace(reopenLog.String()))
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close(reopen) error = %v", err)
	}
}

func TestOpenRejectsForeignFileWithoutWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign.db")
	db, err := sql.Open(openSQLiteDriver, path)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	if _, err := db.ExecContext(context.Background(), "CREATE TABLE foreign_data(value TEXT)"); err != nil {
		_ = db.Close()
		t.Fatalf("create plain SQLite file error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close plain SQLite file error = %v", err)
	}

	before, err := fileSHA256(path)
	if err != nil {
		t.Fatalf("hash before error = %v", err)
	}
	_, err = Open(context.Background(), path, nil)
	var foreignErr *ForeignFileError
	if !errors.As(err, &foreignErr) {
		t.Fatalf("Open(foreign) error = %v, want *ForeignFileError", err)
	}
	if foreignErr.Path != path {
		t.Fatalf("ForeignFileError.Path = %q, want %q", foreignErr.Path, path)
	}
	after, hashErr := fileSHA256(path)
	if hashErr != nil {
		t.Fatalf("hash after error = %v", hashErr)
	}
	t.Logf("foreign refusal: %v; sha256 before=%s after=%s", err, before, after)
	if before != after {
		t.Fatalf("foreign file hash changed: before=%s after=%s", before, after)
	}
}

type receiptField struct {
	name  string
	value string
}

func assertReceiptFields(t *testing.T, receipt string, fields []receiptField) {
	t.Helper()
	for _, field := range fields {
		if !strings.Contains(receipt, field.value) {
			t.Errorf("receipt missing %s (%q): %s", field.name, field.value, strings.TrimSpace(receipt))
		}
	}
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
