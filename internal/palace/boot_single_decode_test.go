package palace

// Boot reads and decodes each database once. Open's citation sweep and
// RecoverAtBoot's owner-loss reconciliation both go through the published
// engine; the second must find the first's engine, not read the files again.
// A decode is observed as the "palace engine loaded from disk" line, which
// loadPublishedLocked logs once per read+decode (engine_published.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type bootLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *bootLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *bootLogBuffer) lines() []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(b.buf.String(), "\n") {
		var ev map[string]any
		if line != "" && json.Unmarshal([]byte(line), &ev) == nil {
			out = append(out, ev)
		}
	}
	return out
}

// writeBootSession leaves dir as a session that wrote: two databases with a
// memory each, one database with a run its owner never settled.
func writeBootSession(t *testing.T, dir string) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "boot-create", Name: "second"}); err != nil {
		t.Fatal(err)
	}
	for _, database := range []string{"main", "second"} {
		if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "boot-save-" + database, Database: database, Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: "boot " + database, Content: "plain body, no citations"}}); err != nil {
			t.Fatal(err)
		}
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("second")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns["run"] = indexRun{RunID: "run", CommandID: "start", Database: "second", Archive: "active", Mode: "missing",
		State: indexStateRunning, Attempt: 1, Revision: 1, Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	store.engines["second"] = candidate
	err = store.saveSnapshotLocked("second")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

// bootDecodes opens dir the way the app boots and returns the run state
// RecoverAtBoot left, the engine-load lines per database, and the citation
// sweep receipts. It closes the store before collecting them: Open's citation
// sweep runs on its own goroutine behind pr #128 and Close waits for it,
// while on main it ran inline in Open, so after Close every boot decode and
// sweep receipt has landed on both.
func bootDecodes(t *testing.T, dir string) (indexRun, map[string][]string, []map[string]any) {
	t.Helper()
	logs := new(bootLogBuffer)
	store, err := Open(context.Background(), dir, "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	index := NewIndexService(context.Background(), store)
	t.Cleanup(func() { _ = index.Close(); _ = store.Close() })
	store.mu.RLock()
	run := store.engines["second"].IndexRuns["run"]
	store.mu.RUnlock()
	if err := index.Close(); err != nil {
		t.Fatalf("close the index service after boot: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close the store after boot: %v", err)
	}
	loads, sweeps := map[string][]string{}, []map[string]any(nil)
	for _, ev := range logs.lines() {
		if ev["msg"] == "palace citation edges sweep" {
			sweeps = append(sweeps, ev)
		}
		if ev["msg"] == "palace engine loaded from disk" || ev["msg"] == "palace database files changed outside the store; engine reloaded" {
			database, _ := ev["database"].(string)
			cause, _ := ev["cause"].(string)
			loads[database] = append(loads[database], cause)
		}
	}
	return run, loads, sweeps
}

// restampBootFiles gives every database file a new modification time, as the
// scale harness's open_written does for "a session that wrote".
func restampBootFiles(t *testing.T, dir string) {
	t.Helper()
	now := time.Now().Add(time.Second)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			if err := os.Chtimes(filepath.Join(dir, entry.Name()), now, now); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// After a session that wrote, Open's citation sweep scans both databases and
// RecoverAtBoot settles the unfinished run: each database is still decoded
// once, the sweep still settles, and the run is still marked interrupted.
func TestBootDecodesEachDatabaseOnce(t *testing.T) {
	for _, restamp := range []bool{false, true} {
		dir := t.TempDir()
		writeBootSession(t, dir)
		if restamp {
			restampBootFiles(t, dir)
		}
		run, loads, sweeps := bootDecodes(t, dir)
		for _, database := range []string{"main", "second"} {
			if len(loads[database]) != 1 {
				t.Errorf("restamp=%v: boot decoded %q %d times (causes %v), want once", restamp, database, len(loads[database]), loads[database])
			}
		}
		if len(sweeps) != 1 || sweeps[0]["databases_scanned"] != float64(2) || sweeps[0]["edge_write_outcome"] != "unchanged" {
			t.Errorf("restamp=%v: citation sweep receipts = %v, want one that scanned both databases and settled unchanged", restamp, sweeps)
		}
		if run.State != indexStateInterrupted {
			t.Errorf("restamp=%v: owner-loss reconciliation left run state %q, want %q", restamp, run.State, indexStateInterrupted)
		}
	}
}
