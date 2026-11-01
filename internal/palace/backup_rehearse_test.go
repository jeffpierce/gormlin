package palace

// backup_rehearse_test.go — targeted regression for backup_rehearse.go /
// backup_structure.go (contracts/catalog/palace-port-manifest.v1.md's
// manifest row for palace-backup.v1.md): "two rehearsals over one unchanged
// Generation produce an identical structure_digest."

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRehearsalStructureDigestStableAcrossTwoReconstructions(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("seed-%d", i), Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("subject %d", i), Content: "content"}}); err != nil {
			t.Fatal(err)
		}
	}

	target := filepath.Join(t.TempDir(), "rehearsal")
	receipt, err := store.Rehearse(ctx, seam.PalaceBackupMutation{CommandID: "rh-1", Action: "rehearse",
		Databases: []string{"main"}, TargetDir: target})
	if err != nil {
		t.Fatal(err)
	}
	if !receipt.VerifyOK {
		t.Fatalf("rehearsal did not verify stable across two reconstructions: cause=%s mismatch=%v", receipt.VerifyCause, receipt.MismatchKeys)
	}
	if receipt.StructureDigest == "" {
		t.Fatal("rehearsal receipt carries no structure digest")
	}

	run1, err := readRehearsalSnapshot(filepath.Join(target, "run-1"), "main")
	if err != nil {
		t.Fatal(err)
	}
	run2, err := readRehearsalSnapshot(filepath.Join(target, "run-2"), "main")
	if err != nil {
		t.Fatal(err)
	}
	digest1 := setStructureDigest(map[string][]byte{"main": canonicalRenderDatabase("main", run1)})
	digest2 := setStructureDigest(map[string][]byte{"main": canonicalRenderDatabase("main", run2)})
	if digest1 != digest2 {
		t.Fatalf("two independent rehearsal reconstructions over one unchanged Generation produced different structure digests: %s vs %s", digest1, digest2)
	}
	// The receipt's own set-level StructureDigest is the same per-database
	// render framed through setStructureDigest (backup_structure.go); recompute
	// it the same way over run-1's decode and confirm it agrees with what the
	// receipt recorded for the original set.
	setLevel := setStructureDigest(map[string][]byte{"main": canonicalRenderDatabase("main", run1)})
	if setLevel != receipt.StructureDigest {
		t.Fatalf("run-1's set-level structure digest %s disagrees with the receipt's recorded %s", setLevel, receipt.StructureDigest)
	}
}

func readRehearsalSnapshot(dir, database string) (*snapshotData, error) {
	snapshot, err := os.ReadFile(filepath.Join(dir, database+".gob"))
	if err != nil {
		return nil, err
	}
	wal, err := os.ReadFile(filepath.Join(dir, database+".gob.wal"))
	if os.IsNotExist(err) {
		wal = nil
		err = nil
	}
	if err != nil {
		return nil, err
	}
	decoded, _, err := replayJournalArtifacts(snapshot, wal, database)
	return decoded, err
}
