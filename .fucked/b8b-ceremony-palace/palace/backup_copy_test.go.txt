package palace

// backup_copy_test.go — targeted regression for backup_copy.go
// (contracts/catalog/palace-port-manifest.v1.md's manifest row for
// palace-backup.v1.md): "a truncated-artifact decode refusal, because a size
// comparison cannot see it." Exercised through VerifyBackup, since that is
// the operator surface the witness plan (palace-backup.v1.md step 4) names.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBackupVerifyRefusesTruncatedArtifactAndRecoversOnGoodBytes(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "seed-1", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "s", Content: "c", Keywords: []string{"k"}}}); err != nil {
		t.Fatal(err)
	}
	receipt, err := store.Backup(ctx, seam.PalaceBackupMutation{CommandID: "bk-1", Action: "backup", Databases: []string{"main"}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.backupSetDir(receipt.SetID), "main.gob")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(good) < 16 {
		t.Fatalf("artifact suspiciously small (%d bytes); truncation test would be meaningless", len(good))
	}

	// A byte-size comparison cannot see this: the truncated file is merely
	// smaller in a way that looks like ordinary variation. Only the decode
	// (verify-by-reload) catches it.
	if err := os.WriteFile(path, good[:8], 0o600); err != nil {
		t.Fatal(err)
	}
	broken, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: receipt.SetID})
	if err != nil {
		t.Fatal(err)
	}
	if broken.OK {
		t.Fatal("verify accepted a truncated artifact as OK")
	}
	if broken.Cause != "backup_artifact_undecodable" {
		t.Fatalf("verify cause = %q, want backup_artifact_undecodable", broken.Cause)
	}

	// Restore the good bytes and observe recovery: verify is a read-time
	// observation, not a standing guarantee, and never wrote to the artifact
	// itself in reaching the refusal above.
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: receipt.SetID})
	if err != nil {
		t.Fatal(err)
	}
	if !recovered.OK {
		t.Fatalf("verify of the restored good set still failed: cause=%s mismatch=%v", recovered.Cause, recovered.MismatchKeys)
	}
	if recovered.ByteDigest != receipt.ByteDigest || recovered.StructureDigest != receipt.StructureDigest {
		t.Fatalf("recovered digests disagree with the original receipt: %+v vs receipt %+v", recovered, receipt)
	}
}
