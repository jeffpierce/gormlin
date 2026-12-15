package palace

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A crashed checkpoint or journal write leaves a temp of one of the four
// shapes parsePalaceTemp matches; the backup must not copy it or count it,
// and logs each skip at DEBUG with name and bytes.
func TestBackupSkipsStaleCheckpointTmp(t *testing.T) {
	root := t.TempDir()
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(context.Background(), root, "main", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	clean, err := store.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	stales := []string{"main.gob.checkpoint.tmp", filepath.Base(checkpointTempPath(root, "main", 9)),
		"main.gob.wal.tmp", filepath.Base(journalTempPath(journalPath(root, "main")))}
	for _, name := range stales {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	nested := filepath.Join(root, "sub")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "x.gob.checkpoint.tmp"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond) // distinct backup stamp
	got, err := store.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range append(stales, filepath.Join("sub", "x.gob.checkpoint.tmp")) {
		if _, err := os.Stat(filepath.Join(got.Path, rel)); !os.IsNotExist(err) {
			t.Fatalf("%s must be absent from the backup: %v", rel, err)
		}
	}
	if got.Files != clean.Files || got.Bytes != clean.Bytes {
		t.Fatalf("stale tmp counted: files %d->%d bytes %d->%d", clean.Files, got.Files, clean.Bytes, got.Bytes)
	}
	out := logs.String()
	for _, name := range stales {
		skips := 0
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "palace backup skipped a temp file") && strings.Contains(line, "file="+name+" ") &&
				strings.Contains(line, "database=main ") && strings.Contains(line, "bytes=4096") {
				skips++
			}
		}
		if skips != 1 {
			t.Fatalf("skip of %s not logged once with file and bytes:\n%s", name, out)
		}
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("backup must not delete the source tmp: %v", err)
		}
	}
}

// Backup takes the lock through lockFor: a warned streak whose last slow hold
// was long ago is ended by the first hold of any length, and that INFO names
// the op that ended it, so the watch saw op=backup.
func TestBackupHoldIsSeenByStoreLockWatch(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(context.Background(), t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	then := time.Now().Add(-5 * time.Minute)
	for i := 0; i < 3; i++ {
		store.lockWatch.observeAt(log, "index_persist_run", "main", 3*time.Second, then.Add(time.Duration(i)*4*time.Second))
	}
	if _, err := store.Backup(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	if !strings.Contains(out, "palace store lock streak ended") || !strings.Contains(out, "ended_by=backup") {
		t.Fatalf("lock watch did not observe op=backup:\n%s", out)
	}
}
