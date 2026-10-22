package palace

// backup_test.go — targeted regression for backup.go/backup_ledger.go
// (contracts/catalog/palace-port-manifest.v1.md's manifest row for
// palace-backup.v1.md): "replay of the same command id returns the original
// receipt ... and performs no second install." Not a port; the quarry has no
// receipt and no replay to regress against.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBackupReplayReturnsOriginalReceiptWithNoSecondInstall(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "seed-1", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "s", Content: "c"}}); err != nil {
		t.Fatal(err)
	}

	req := seam.PalaceBackupMutation{CommandID: "bk-1", Action: "backup", Databases: []string{"main"}}
	first, err := store.Backup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Replayed {
		t.Fatal("the first backup command reported itself as a replay")
	}
	artifactPath := filepath.Join(store.backupSetDir(first.SetID), "main.gob")
	before, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(artifactPath)
	if err != nil {
		t.Fatal(err)
	}

	second, err := store.Backup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Replayed {
		t.Fatal("an identical repeat of the same command id was not reported as a replay")
	}
	if second.SetID != first.SetID || second.ByteDigest != first.ByteDigest || second.StructureDigest != first.StructureDigest {
		t.Fatalf("a replay returned a different receipt: %+v vs %+v", first, second)
	}

	afterInfo, err := os.Stat(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatal("a replay rewrote the artifact file; copies should be zero")
	}
	after, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a replay changed the artifact's bytes")
	}

	// The same command id with a genuinely different request is a conflict,
	// not a second receipt.
	conflict := seam.PalaceBackupMutation{CommandID: "bk-1", Action: "backup", Databases: []string{"main"},
		ExpectedGeneration: map[string]string{"main": "0000000000000000000000000000000000000000000000000000000000000000"}}
	if _, err := store.Backup(ctx, conflict); err == nil {
		t.Fatal("a conflicting payload at the same command id was accepted")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != seam.CodeCommitConflict {
			t.Fatalf("conflicting replay error = %v, want ERR-COMMIT-CONFLICT", err)
		}
	}
}
