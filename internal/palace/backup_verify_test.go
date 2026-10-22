package palace

// backup_verify_test.go — targeted regression for backup_verify.go
// (contracts/catalog/palace-port-manifest.v1.md's manifest row for
// palace-backup.v1.md): "artifact identity mismatch refusal, a shared wire
// rule — an artifact may not be restored into another database."

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBackupArtifactIdentityMismatchRefused(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := store.Backup(ctx, seam.PalaceBackupMutation{CommandID: "bk-1", Action: "backup", Databases: []string{"main"}})
	if err != nil {
		t.Fatal(err)
	}
	setDir := store.backupSetDir(receipt.SetID)
	raw, err := os.ReadFile(filepath.Join(setDir, "main.gob"))
	if err != nil {
		t.Fatal(err)
	}
	// A file named other.gob whose decoded snapshot identity is still "main":
	// exactly the case the identity check exists to catch.
	if err := os.WriteFile(filepath.Join(setDir, "other.gob"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err = readSetArtifacts(setDir, []string{"other"})
	if err == nil {
		t.Fatal("an artifact whose decoded identity disagrees with the name it was read under was accepted")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "backup_identity_mismatch" || typed.Code != seam.CodeRouteUnavailable {
		t.Fatalf("error = %v, want ERR-ROUTE-UNAVAILABLE / backup_identity_mismatch", err)
	}

	// The database it actually belongs to still reads and verifies cleanly.
	snaps, _, err := readSetArtifacts(setDir, []string{"main"})
	if err != nil || snaps["main"] == nil {
		t.Fatalf("reading the artifact under its own identity failed: %v", err)
	}
}
