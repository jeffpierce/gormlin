//go:build !palacescale

package palace

// walframes_rollback_fixture_test.go — writes the two Palace directories the
// rollback witness opens with the wave 2 build (61309bc1d): <dir>/clean, closed
// cleanly by this build, and <dir>/crash, the files as a kill would leave them
// with state frames in the journal. manifest.txt lists every memory with its
// vector length and sum. Run only with GORMLIN_WALFRAMES_FIXTURE=<empty dir>.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWalframesRollbackFixture(t *testing.T) {
	root := os.Getenv("GORMLIN_WALFRAMES_FIXTURE")
	if root == "" {
		t.Skip("set GORMLIN_WALFRAMES_FIXTURE to an empty directory to write the rollback fixture")
	}
	ctx := context.Background()
	store, dir, _ := stateTestStore(t)
	ids := []int64{}
	for i := 0; i < 6; i++ {
		ids = append(ids, engineTestSave(t, store, fmt.Sprintf("fixture-%d", i), fmt.Sprintf("pokemon %d", i), fmt.Sprintf("entry %d of the fixture", i)))
	}
	stateTestEmbed(t, store, "operator-embed", ids[0])
	if err := engineTestIndexRun(ctx, store); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "late-save", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "late", Content: "saved after the index run, not embedded"}}); err != nil {
		t.Fatal(err)
	}
	published, _ := publishedNow(store, "main")
	manifest := fixtureManifest(published)
	crash := filepath.Join(root, "crash")
	copyDirFiles(t, dir, crash)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	copyDirFiles(t, dir, filepath.Join(root, "clean"))
	if err := os.WriteFile(filepath.Join(root, "manifest.txt"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("crash journal frames by action: %v", walActions(t, journalPath(crash, "main")))
	t.Logf("clean journal frames by action: %v", walActions(t, journalPath(filepath.Join(root, "clean"), "main")))
	t.Logf("manifest:\n%s", manifest)
}

// TestWalframesRecoverForRollback is the documented recovery before a rollback:
// open the Palace with this build and close it cleanly. Close loads and folds
// any database a crash left with state frames, even one nothing opened.
// Run only with GORMLIN_WALFRAMES_RECOVER=<palace directory>.
func TestWalframesRecoverForRollback(t *testing.T) {
	dir := os.Getenv("GORMLIN_WALFRAMES_RECOVER")
	if dir == "" {
		t.Skip("set GORMLIN_WALFRAMES_RECOVER to a Palace directory to open and close it once")
	}
	t.Logf("before: journal frames by action %v", walActions(t, journalPath(dir, "main")))
	var logs syncBuffer
	store, err := Open(context.Background(), dir, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	t.Logf("after: journal frames by action %v", walActions(t, journalPath(dir, "main")))
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "checkpoint") || strings.Contains(line, "engine loaded") {
			t.Logf("log: %s", line)
		}
	}
}

// fixtureManifest is one line per memory: id, subject, vector length and sum,
// in the same format the wave 2 witness prints.
func fixtureManifest(engine *snapshotData) string {
	ids := make([]int64, 0, len(engine.Memories))
	for id := range engine.Memories {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var b strings.Builder
	for _, id := range ids {
		m := engine.Memories[id]
		sum := float32(0)
		for _, v := range m.Vector {
			sum += v
		}
		fmt.Fprintf(&b, "id=%d subject=%q vector_len=%d vector_sum=%.4f\n", id, m.Subject, len(m.Vector), sum)
	}
	return b.String()
}

func copyDirFiles(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(to, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(from, entry.Name()))
		if err == nil {
			err = os.WriteFile(filepath.Join(to, entry.Name()), raw, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
