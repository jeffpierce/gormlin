//go:build !palacescale

package palace

// store_open_stale_tmp_test.go - Open clears the snapshot-sized temp file a
// crashed off-lock checkpoint left, and only that (gormlin_bugs:583).

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// staleTmpFixture builds a closed palace with a real snapshot and journal and
// returns its directory and the engine image it holds.
func staleTmpFixture(t *testing.T) (string, *snapshotData) {
	t.Helper()
	store, dir, _ := stateTestStore(t)
	engineTestSave(t, store, "a", "alpha", "alpha body")
	engineTestSave(t, store, "b", "beta", "beta body")
	published, _ := publishedNow(store, "main")
	want := engineImage(t, published)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, want
}

func staleTmpOpen(t *testing.T, dir string) (*Store, string) {
	t.Helper()
	var logs syncBuffer
	store, err := Open(context.Background(), dir, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, logs.String()
}

func staleTmpWrite(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func staleTmpRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestOpenRemovesStaleCheckpointTemps(t *testing.T) {
	dir, want := staleTmpFixture(t)
	snapBefore, walBefore := staleTmpRead(t, filepath.Join(dir, "main.gob")), staleTmpRead(t, journalPath(dir, "main"))
	staleTmpWrite(t, filepath.Join(dir, "main.gob.checkpoint.tmp"), 4096)
	staleTmpWrite(t, filepath.Join(dir, "other.gob.checkpoint.tmp"), 7)
	// Lookalikes that are not checkpoint temps stay.
	keep := []string{"main.gob.tmp", "notes.checkpoint.tmp", "main.gob.checkpoint.tmp.keep"}
	for _, name := range keep {
		staleTmpWrite(t, filepath.Join(dir, name), 3)
	}

	store, logs := staleTmpOpen(t, dir)

	for _, name := range []string{"main.gob.checkpoint.tmp", "other.gob.checkpoint.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s was not removed (stat err %v)", name, err)
		}
	}
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s is not a checkpoint temp and was touched: %v", name, err)
		}
	}
	if n := strings.Count(logs, `msg="palace stale checkpoint temp removed"`); n != 2 {
		t.Fatalf("want 2 INFO lines, got %d:\n%s", n, logs)
	}
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "database=main bytes=4096") {
			if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "cause=left_by_interrupted_checkpoint") {
				t.Fatalf("the removal line is not INFO with its cause: %s", line)
			}
			goto other
		}
	}
	t.Fatalf("no removal line names database=main bytes=4096:\n%s", logs)
other:
	if !strings.Contains(logs, "database=other bytes=7 cause=left_by_interrupted_checkpoint") {
		t.Fatalf("no removal line for database=other bytes=7:\n%s", logs)
	}
	if strings.Contains(logs, "level=WARN") || strings.Contains(logs, "level=ERROR") {
		t.Fatalf("a clean removal logged WARN or ERROR:\n%s", logs)
	}
	if !bytes.Equal(snapBefore, staleTmpRead(t, filepath.Join(dir, "main.gob"))) || !bytes.Equal(walBefore, staleTmpRead(t, journalPath(dir, "main"))) {
		t.Fatal("Open changed the real snapshot or the journal")
	}
	store.mu.Lock()
	engine, err := store.loadEngineLocked("main")
	store.mu.Unlock()
	if err != nil || !reflect.DeepEqual(engineImage(t, engine), want) {
		t.Fatalf("the database does not load as it was (%v)", err)
	}
}

func TestOpenWithNoStaleTempLogsNothingAboutThem(t *testing.T) {
	dir, _ := staleTmpFixture(t)
	_, logs := staleTmpOpen(t, dir)
	if strings.Contains(logs, "stale checkpoint temp") {
		t.Fatalf("no temp existed, yet:\n%s", logs)
	}
}

// A temp that cannot be removed is a WARN with the real error; Open succeeds
// and the file is left as it was.
func TestOpenWarnsWhenAStaleTempCannotBeRemoved(t *testing.T) {
	dir, _ := staleTmpFixture(t)
	path := filepath.Join(dir, "main.gob.checkpoint.tmp")
	staleTmpWrite(t, path, 64)
	real := removeStaleCheckpointTemp
	removeStaleCheckpointTemp = func(p string) error {
		if p == path {
			return &os.PathError{Op: "remove", Path: p, Err: errors.New("access denied (injected)")}
		}
		return real(p)
	}
	t.Cleanup(func() { removeStaleCheckpointTemp = real })

	_, logs := staleTmpOpen(t, dir)

	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, `msg="palace stale checkpoint temp not removed; it stays until the next checkpoint of its database"`) ||
		!strings.Contains(logs, "access denied (injected)") || !strings.Contains(logs, "database=main bytes=64") {
		t.Fatalf("the failed removal was not one WARN with the error:\n%s", logs)
	}
	if strings.Contains(logs, "palace stale checkpoint temp removed") {
		t.Fatalf("a removal that failed was logged as done:\n%s", logs)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the temp should still be there: %v", err)
	}
}

// On Windows a file held open cannot be deleted: the real error, no injection.
func TestOpenWarnsWhenAStaleTempIsHeldOpen(t *testing.T) {
	if os.PathSeparator != '\\' {
		t.Skip("an open file can be deleted off Windows")
	}
	dir, _ := staleTmpFixture(t)
	path := filepath.Join(dir, "main.gob.checkpoint.tmp")
	staleTmpWrite(t, path, 64)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	_, logs := staleTmpOpen(t, dir)

	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "palace stale checkpoint temp not removed") || !strings.Contains(logs, "error=") {
		t.Fatalf("a held temp was not one WARN with the error:\n%s", logs)
	}
}
