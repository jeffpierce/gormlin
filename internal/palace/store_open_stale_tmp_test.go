//go:build !palacescale

package palace

// store_open_stale_tmp_test.go - Open clears every checkpoint and journal temp
// an earlier process left, and only those (gormlin_bugs:583, :605).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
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

// staleTemp is one planted temp: its name, size, and the database and writer
// its removal line must name.
type staleTemp struct {
	name, database, writer string
	size                   int
}

// staleTempShapes is one file of every temp shape: the names today's writers
// build (checkpointTempPath, journalTempPath), the same shapes spelled out,
// the old fixed names, and a database name with a dot in it.
func staleTempShapes(dir string) []staleTemp {
	return []staleTemp{
		{filepath.Base(checkpointTempPath(dir, "main", 5)), "main", "checkpoint", 4096},
		{filepath.Base(journalTempPath(journalPath(dir, "main"))), "main", "journal_write", 33},
		{"main.gob.checkpoint.tmp", "main", "checkpoint", 4095},
		{"main.gob.wal.tmp", "main", "journal_write", 31},
		{"other.18446744073709551615-0123456789abcdef.gob.checkpoint.tmp", "other", "checkpoint", 7},
		{"other.gob.wal.fedcba9876543210.tmp", "other", "journal_write", 8},
		{"my.db.3-00000000000000ff.gob.checkpoint.tmp", "my.db", "checkpoint", 9},
		{"my.db.gob.wal.tmp", "my.db", "journal_write", 10},
	}
}

// staleTempNearMisses are files that look like temps and are not; each must
// survive Open and Backup.
var staleTempNearMisses = []string{"main.gob.bak", "notes.tmp", "main.gob.checkpoint.tmpx", "main.gob.tmp",
	"notes.checkpoint.tmp", "main.gob.checkpoint.tmp.keep", "main.gob.wal.tmp.keep",
	".gob.wal.tmp", ".gob.checkpoint.tmp", "main.gob.wal.0123456789ABCDEF.tmp",
	"main.gob.wal.0123456789abcde.tmp", "main.gob.wal.0123456789abcdef0.tmp", "main.gob.wal..tmp"}

// staleTempDirs are directories with temp names; Open leaves them alone.
var staleTempDirs = []string{"notes.gob.checkpoint.tmp", "notes.4-0123456789abcdef.gob.checkpoint.tmp", "notes.gob.wal.0123456789abcdef.tmp"}

// TestOpenRemovesEveryLeftoverTempShape plants each temp shape the palace
// writes and opens the store: each is removed with one INFO naming its path,
// bytes and database, and nothing else in the directory is touched. This is
// what the WARNs promising "removed at the next Open" rest on.
func TestOpenRemovesEveryLeftoverTempShape(t *testing.T) {
	dir, want := staleTmpFixture(t)
	snapBefore, walBefore := staleTmpRead(t, filepath.Join(dir, "main.gob")), staleTmpRead(t, journalPath(dir, "main"))
	temps := staleTempShapes(dir)
	for _, temp := range temps {
		staleTmpWrite(t, filepath.Join(dir, temp.name), temp.size)
	}
	for _, name := range staleTempNearMisses {
		staleTmpWrite(t, filepath.Join(dir, name), 3)
	}
	for _, name := range staleTempDirs {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	store, logs := staleTmpOpen(t, dir)

	for _, temp := range temps {
		path := filepath.Join(dir, temp.name)
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s was not removed (stat err %v)", temp.name, err)
		}
		lines := logLines(logs, `msg="palace leftover temp file removed"`, temp.name)
		if len(lines) != 1 {
			t.Fatalf("%s: want one removal line, got %d:\n%s", temp.name, len(lines), logs)
		}
		line := lines[0]
		for _, part := range []string{"level=INFO", "database=" + temp.database + " ", "written_by=" + temp.writer,
			fmt.Sprintf("bytes=%d ", temp.size), "cause=left_by_an_earlier_process"} {
			if !strings.Contains(line, part) {
				t.Fatalf("%s: the removal line lacks %q: %s", temp.name, part, line)
			}
		}
		if !strings.Contains(line, "path="+path+" ") && !strings.Contains(line, "path="+strconv.Quote(path)+" ") {
			t.Fatalf("%s: the removal line does not name the path %s: %s", temp.name, path, line)
		}
		t.Logf("Open: %s", line)
	}
	for _, name := range append(append([]string{"main.gob", "main.gob.wal"}, staleTempNearMisses...), staleTempDirs...) {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s is not a palace temp file and was touched: %v", name, err)
		}
	}
	// The catalog's own temp is not planted: Open's catalog save writes and
	// renames that fixed name itself.
	if _, ok := parsePalaceTemp("_gormlin-meta.gob.tmp"); ok {
		t.Fatal("the catalog temp matched as a palace temp")
	}
	if n := strings.Count(logs, `msg="palace leftover temp file removed"`); n != len(temps) {
		t.Fatalf("want %d INFO lines, got %d:\n%s", len(temps), n, logs)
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
	if strings.Contains(logs, "leftover temp") {
		t.Fatalf("no temp existed, yet:\n%s", logs)
	}
}

// A temp that cannot be removed is a WARN with the real error; Open succeeds
// and the file is left as it was.
func TestOpenWarnsWhenAStaleTempCannotBeRemoved(t *testing.T) {
	dir, _ := staleTmpFixture(t)
	path := filepath.Join(dir, "main.7-0123456789abcdef.gob.checkpoint.tmp")
	staleTmpWrite(t, path, 64)
	real := removeStaleTemp
	removeStaleTemp = func(p string) error {
		if p == path {
			return &os.PathError{Op: "remove", Path: p, Err: errors.New("access denied (injected)")}
		}
		return real(p)
	}
	t.Cleanup(func() { removeStaleTemp = real })

	_, logs := staleTmpOpen(t, dir)

	warns := logLines(logs, "level=WARN", `msg="palace leftover temp file not removed"`, "access denied (injected)",
		"database=main written_by=checkpoint", "bytes=64", `effect="left on disk; no write reuses its name; the next Open tries again"`)
	if len(warns) != 1 {
		t.Fatalf("the failed removal was not one WARN with the error:\n%s", logs)
	}
	if strings.Contains(logs, "palace leftover temp file removed") {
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
	path := journalTempPath(journalPath(dir, "main"))
	staleTmpWrite(t, path, 64)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	_, logs := staleTmpOpen(t, dir)

	if len(logLines(logs, "level=WARN", "palace leftover temp file not removed", "written_by=journal_write", "error=")) != 1 {
		t.Fatalf("a held temp was not one WARN with the error:\n%s", logs)
	}
}
