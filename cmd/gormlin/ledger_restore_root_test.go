package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// A backup whose saved settings keep the data in another folder must not be
// restored over this profile: in the witnessed failure a pre-relocation copy
// of an adopted profile pointed transcripts, memory and logs back into the
// adoption source. The same backup restores into the folder it names.
func TestRestoreRefusesBackupFromAnotherDataRoot(t *testing.T) {
	ctx := context.Background()
	source := t.TempDir()
	db := freshStartupLedger(t, source)
	_ = freshStartupConfig(t, db, source, true)
	backup := filepath.Join(t.TempDir(), "copy.db")
	if _, err := db.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "ledger", "gormlin-ledger.db")

	err := restoreKeepsDataRoot(ctx, missing, backup, t.TempDir())
	var refusal *ledger.RestoreRefusal
	if !errors.As(err, &refusal) || refusal.Check != "data_root" {
		t.Fatalf("restore into another profile root: got %v, want data_root refusal", err)
	}
	if err := restoreKeepsDataRoot(ctx, missing, backup, source); err != nil {
		t.Fatalf("restore into the backup's own root refused: %v", err)
	}
}
