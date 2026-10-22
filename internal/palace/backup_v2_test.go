package palace

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJournalBackupV2VerifyRestoreAndTamperRefusal(t *testing.T) {
	ctx := context.Background()
	sourceDir := t.TempDir()
	store, err := Open(ctx, sourceDir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "save-v2", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "subject", Content: "journaled content"}})
	if err != nil {
		t.Fatal(err)
	}
	// Model a durable embedding checkpoint, then append another real mutation
	// so this backup exercises both the snapshot's vector metadata and a WAL.
	store.mu.Lock()
	seeded := store.engines["main"].Memories[saved.Memory.ID]
	seeded.Vector = []float32{0.25, -0.5, 0.75}
	seeded.EmbedModel, seeded.EmbedModelVersion = "fixture-model", "v1"
	seeded.EmbedModelDigest = "fixture-model-digest"
	if err := store.checkpointJournalLocked("main", store.engines["main"]); err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	store.mu.Unlock()
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "save-after-checkpoint", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "after checkpoint", Content: "journal frame"}}); err != nil {
		t.Fatal(err)
	}
	backup, err := store.Backup(ctx, seam.PalaceBackupMutation{CommandID: "backup-v2", Action: "backup", Databases: []string{"main"}})
	if err != nil {
		t.Fatal(err)
	}
	if backup.FormatVersion != backupV2FormatVersion || backup.ManifestDigest == "" {
		t.Fatalf("backup receipt omitted v2 manifest identity: %+v", backup)
	}
	if got, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: backup.SetID}); err != nil || !got.OK {
		t.Fatalf("new backup did not verify: result=%+v err=%v", got, err)
	}

	setDir := store.backupSetDir(backup.SetID)
	for _, name := range []string{"main.gob", "main.gob.wal", "_gormlin-meta.gob", backupV2ManifestName} {
		if _, err := os.Stat(filepath.Join(setDir, name)); err != nil {
			t.Fatalf("expected v2 artifact %s: %v", name, err)
		}
	}
	for _, name := range []string{"main.gob.wal", "_gormlin-meta.gob", backupV2ManifestName} {
		path := filepath.Join(setDir, name)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(append([]byte(nil), original...), 1), 0o600); err != nil {
			t.Fatal(err)
		}
		verified, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: backup.SetID})
		if err != nil || verified.OK {
			t.Fatalf("modified %s was accepted: result=%+v err=%v", name, verified, err)
		}
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"main.gob.wal", "_gormlin-meta.gob"} {
		path := filepath.Join(setDir, name)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		verified, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: backup.SetID})
		if err != nil || verified.OK {
			t.Fatalf("missing %s was accepted: result=%+v err=%v", name, verified, err)
		}
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extra := filepath.Join(setDir, "unexpected.wal")
	if err := os.WriteFile(extra, []byte("unmanifested"), 0o600); err != nil {
		t.Fatal(err)
	}
	if verified, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: backup.SetID}); err != nil || verified.OK {
		t.Fatalf("unmanifested WAL-like file was accepted: result=%+v err=%v", verified, err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}

	// Restore copies the captured bytes, including the journal and catalog;
	// reopening the target must expose the journaled mutation and its vector.
	target := filepath.Join(t.TempDir(), "restored")
	if _, err := store.Restore(ctx, seam.PalaceBackupMutation{CommandID: "restore-v2", Action: "restore", SetID: backup.SetID, TargetDir: target}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, target, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.Get(ctx, "main", saved.Memory.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Content != "journaled content" || len(loaded.Vector) != 3 || loaded.Vector[0] != 0.25 || loaded.Vector[2] != 0.75 ||
		loaded.EmbedModel != "fixture-model" || loaded.EmbedModelVersion != "v1" || loaded.EmbedModelDigest != "fixture-model-digest" {
		t.Fatalf("restored journal state changed: %+v", loaded)
	}
}

func TestLegacySnapshotOnlyBackupRemainsVerifiable(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(store.dir, "main.gob"))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := decodeSnapshotBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	setID := "legacy-snapshot-set"
	setDir := store.backupSetDir(setID)
	if err := os.MkdirAll(setDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(setDir, "main.gob"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	rawFiles := map[string][]byte{"main": raw}
	snaps := map[string]*snapshotData{"main": snapshot}
	byteDigest, structureDigest, counts := setLevelDigests(rawFiles, snaps)
	writer := store.writerStamp(ctx, "backup-v1-fixture")
	receipt := backupReceipt{CommandID: "legacy-command", RequestDigest: "legacy-request", Action: "backup", SetID: setID,
		Databases: []backupDatabaseResult{{Database: "main"}}, Artifacts: []backupArtifactRecord{{Database: "main", FileName: "main.gob", Bytes: int64(len(raw))}},
		ByteDigest: byteDigest, StructureDigest: structureDigest, Counts: counts, VerifyOK: true, SavedAt: backupNow()}
	if err := store.backupLedgerRecord(receipt, writer); err != nil {
		t.Fatal(err)
	}
	verified, err := store.VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: setID})
	if err != nil || !verified.OK {
		t.Fatalf("legacy snapshot-only set stopped verifying: result=%+v err=%v", verified, err)
	}
}

func TestBackupV2ManifestRejectsOversizedArtifactBeforeRead(t *testing.T) {
	item := backupV2Artifact{Database: "main", FileName: "main.gob", Bytes: backupMaxArtifactBytes + 1,
		SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	receipt := []backupArtifactRecord{{Database: item.Database, FileName: item.FileName, Bytes: item.Bytes, SHA256: item.SHA256}}
	if equalBackupV2Artifacts(receipt, []backupV2Artifact{item}) {
		t.Fatal("manifest admitted an artifact over the 512 MiB bound")
	}
}
