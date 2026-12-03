//go:build !palacescale

package palace

// cjoin_witness_test.go - witnesses on the joined palace fixes (c_join): a
// stale checkpoint temp is removed at Open with one INFO and is never in a
// backup, and a backup, maintenance repair or answer import holding the Store
// lock over 2 s reaches the lock watch under its own name. The slow hold is
// real: the Store's logger stalls on a line each operation writes while it
// holds the lock.

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stallHandler sleeps once, inside Handle, on the first record with message
// msg (and attribute key=value when key is set), so the caller's lock hold
// lasts that much longer.
type stallHandler struct {
	slog.Handler
	msg, key, value string
	stall           time.Duration
	done            *atomic.Bool
}

func (h stallHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg && h.matches(r) && h.done.CompareAndSwap(false, true) {
		time.Sleep(h.stall)
	}
	return h.Handler.Handle(ctx, r)
}

func (h stallHandler) matches(r slog.Record) bool {
	if h.key == "" {
		return true
	}
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = a.Key == h.key && a.Value.String() == h.value
		return !found
	})
	return found
}

func (h stallHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.Handler = h.Handler.WithAttrs(attrs)
	return h
}

func (h stallHandler) WithGroup(name string) slog.Handler {
	h.Handler = h.Handler.WithGroup(name)
	return h
}

func stallLog(logs *syncBuffer, msg, key, value string) *slog.Logger {
	inner := slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})
	return slog.New(stallHandler{Handler: inner, msg: msg, key: key, value: value,
		stall: storeLockSlowHold + 300*time.Millisecond, done: &atomic.Bool{}})
}

// logLines are the lines of text that contain every one of parts.
func logLines(text string, parts ...string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		keep := line != ""
		for _, p := range parts {
			keep = keep && strings.Contains(line, p)
		}
		if keep {
			out = append(out, line)
		}
	}
	return out
}

func TestJoinStaleCheckpointTempRemovedAtOpenAndNeverBackedUp(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	first, err := Open(ctx, dir, "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Set(ctx, "main", seam.PalaceMemory{MemoryType: "note", Subject: "kept", Content: "a memory the backup must carry"}); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "main.gob.checkpoint.tmp") // what a checkpoint killed mid-write leaves
	if err := os.WriteFile(stale, make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	store, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	removed := logLines(logs.String(), "palace leftover temp file removed")
	if len(removed) != 1 || !strings.Contains(removed[0], "level=INFO") || !strings.Contains(removed[0], "database=main ") || !strings.Contains(removed[0], "bytes=8192") {
		t.Fatalf("Open logged %d removal lines, want one INFO for main:\n%s", len(removed), logs.String())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the stale temp is still in the data directory: %v", err)
	}
	t.Logf("Open: %s", removed[0])
	// A temp that appears after Open (a checkpoint of this session cut off) is
	// not the backup's either.
	if err := os.WriteFile(filepath.Join(dir, "main.gob.checkpoint.tmp"), []byte("half a snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	backup, err := store.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var copied []string
	_ = filepath.WalkDir(backup.Path, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(backup.Path, path)
			copied = append(copied, rel)
		}
		return nil
	})
	for _, rel := range copied {
		if strings.HasSuffix(rel, ".gob.checkpoint.tmp") {
			t.Fatalf("the backup holds %s; files: %v", rel, copied)
		}
	}
	skipped := logLines(logs.String(), "palace backup skipped a temp file", "main.gob.checkpoint.tmp")
	if len(skipped) != 1 || len(copied) != backup.Files {
		t.Fatalf("backup files %d (receipt %d) %v; skip lines %v", len(copied), backup.Files, copied, skipped)
	}
	t.Logf("Backup: %d files, %d bytes, copied %v", backup.Files, backup.Bytes, copied)
	t.Logf("Backup: %s", skipped[0])
}

// slowHoldWitness checks that the watch logged op's >2 s hold on database.
func slowHoldWitness(t *testing.T, logs *syncBuffer, op, database string) {
	t.Helper()
	lines := logLines(logs.String(), "palace store lock held over 2 s", "held_by="+op, "database="+database)
	if len(lines) != 1 {
		t.Fatalf("the lock watch did not report %s's hold on %q once:\n%s", op, database, logs.String())
	}
	t.Logf("%s: %s", op, lines[0])
}

func TestJoinSlowBackupHoldReachesTheLockWatch(t *testing.T) {
	var logs syncBuffer
	store, err := Open(context.Background(), t.TempDir(), "main", stallLog(&logs, "palace backup", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Backup(context.Background()); err != nil {
		t.Fatal(err)
	}
	slowHoldWitness(t, &logs, "backup", `""`)
}

func TestJoinSlowRepairHoldReachesTheLockWatch(t *testing.T) {
	f := newMaintenanceFixture(t)
	f.memory("", "body whose first words become the subject")
	var logs syncBuffer
	f.store.log = stallLog(&logs, "palace checkpoint", "trigger", "maintenance_repair")
	receipt, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{Database: "main", Action: seam.PalaceMaintenanceActionRepairSubjects})
	if err != nil || receipt.Repaired != 1 {
		t.Fatalf("repair: %+v %v", receipt, err)
	}
	slowHoldWitness(t, &logs, "maintenance_repair", "main")
}

func TestJoinSlowAnswerImportHoldReachesTheLockWatch(t *testing.T) {
	ctx := context.Background()
	var logs syncBuffer
	store, err := Open(ctx, t.TempDir(), "main", stallLog(&logs, "palace answer snapshot read", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, subject := range []string{"a", "b", "c"} {
		if _, err := store.Set(ctx, "main", seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: "body"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ImportAnswer(ctx, "main", answerReadsInput("o1", "m1", "an imported answer")); err != nil {
		t.Fatal(err)
	}
	slowHoldWitness(t, &logs, "answer_import", "main")
	finished := logLines(logs.String(), "palace answer import finished", "first_read=published", "readback_read=true")
	if len(finished) != 1 {
		t.Fatalf("the import did not finish from the published engine with its readback verify:\n%s", logs.String())
	}
	t.Logf("answer_import: %s", finished[0])
}
