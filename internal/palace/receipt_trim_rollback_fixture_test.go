//go:build !palacescale

package palace

// receipt_trim_rollback_fixture_test.go - the Palace directories the rollback
// witness (testdata/walframes_rollback_witness.go.txt) opens with an earlier
// build (61309bc1d or ef0e2c986) once checkpoints trim embedding receipts
// (journal_checkpoint_trim.go). <dir>/crash is a trimmed snapshot with save and
// embed frames on top, as a kill leaves it; <dir>/clean is the same Palace after
// this build's Close. manifest.txt lists every memory in the witness's format.
// Run only with GORMLIN_RECEIPTTRIM_FIXTURE=<empty dir>.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiptTrimRollbackFixture(t *testing.T) {
	root := os.Getenv("GORMLIN_RECEIPTTRIM_FIXTURE")
	if root == "" {
		t.Skip("set GORMLIN_RECEIPTTRIM_FIXTURE to an empty directory to write the receipt trim rollback fixture")
	}
	store, dir, logs, ids := trimTestStore(t, 80)
	setCheckpointFloor(store, 1)
	stateTestEmbed(t, store, "trigger", ids[0])
	store.ckpt.wg.Wait()
	setCheckpointFloor(store, 1<<40)
	if !strings.Contains(logs.String(), "palace checkpoint trimmed embedding receipts") {
		t.Fatalf("the wal_size checkpoint did not trim:\n%s", logs.String())
	}
	trimmed := len(diskSnapshot(t, dir).EmbeddingReceipts)
	for i := 0; i < 3; i++ {
		id := engineTestSave(t, store, fmt.Sprintf("top-%d", i), fmt.Sprintf("on top %d", i), "saved over the trimmed snapshot")
		stateTestEmbed(t, store, fmt.Sprintf("top-embed-%d", i), id)
	}
	stateTestEmbed(t, store, "top-reembed", ids[1])
	published, _ := publishedNow(store, "main")
	manifest := fixtureManifest(published)
	crash := filepath.Join(root, "crash")
	copyDirFiles(t, dir, crash)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	clean := filepath.Join(root, "clean")
	copyDirFiles(t, dir, clean)
	if err := os.WriteFile(filepath.Join(root, "manifest.txt"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("crash: snapshot receipts %d (published engine %d, receipts before the trim %d), journal frames by action %v",
		len(diskSnapshot(t, crash).EmbeddingReceipts), len(published.EmbeddingReceipts), len(ids)+1, walActions(t, journalPath(crash, "main")))
	t.Logf("clean: snapshot receipts %d, journal frames by action %v", len(diskSnapshot(t, clean).EmbeddingReceipts), walActions(t, journalPath(clean, "main")))
	if trimmed > receiptDebugTail+1 {
		t.Fatalf("the trimmed snapshot holds %d receipts", trimmed)
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "trimmed embedding receipts") || strings.Contains(line, `msg="palace checkpoint" `) {
			t.Logf("log: %s", line)
		}
	}
	t.Logf("manifest:\n%s", manifest)
}
