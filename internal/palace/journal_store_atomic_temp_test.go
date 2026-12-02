//go:build !palacescale

package palace

// journal_store_atomic_temp_test.go - atomicWriteSync writes every journal
// replacement through a temp of its own and never drops a failed removal:
// one WARN with the real error. Portable parts; the held-open witness is in
// journal_store_atomic_temp_windows_test.go.

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var journalTempName = regexp.MustCompile(`^main\.gob\.wal\.[0-9a-f]{16}\.tmp$`)

func withAtomicSeams(t *testing.T, seams *atomicTempSeams) {
	t.Helper()
	atomicSeams.Store(seams)
	t.Cleanup(func() { atomicSeams.Store(nil) })
}

// TestAtomicWriteSyncTempIsPerWrite: two writes of one journal use two
// different temp names, both <db>.gob.wal.<16 hex>.tmp beside the journal,
// and leave no temp behind.
func TestAtomicWriteSyncTempIsPerWrite(t *testing.T) {
	dir := t.TempDir()
	path := journalPath(dir, "main")
	var names []string
	withAtomicSeams(t, &atomicTempSeams{afterClosed: func(tmp string) { names = append(names, tmp) }})
	for _, body := range []string{"first", "second"} {
		if err := atomicWriteSync(path, []byte(body)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != body {
			t.Fatalf("journal = %q, %v; want %q", got, err, body)
		}
	}
	if len(names) != 2 || names[0] == names[1] {
		t.Fatalf("want two different temp names, got %v", names)
	}
	for _, tmp := range names {
		if filepath.Dir(tmp) != dir || !journalTempName.MatchString(filepath.Base(tmp)) {
			t.Fatalf("bad journal temp path %s", tmp)
		}
		if _, err := os.Stat(tmp); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("temp %s left behind: %v", tmp, err)
		}
	}
}

// TestAtomicWriteSyncReportsAFailedRemoval: a write whose rename fails (the
// temp is taken away before it) and whose temp cannot then be removed returns
// its own error and logs one WARN with the database, path, the real removal
// error, the write's error and the effect. A temp already gone, or removed,
// logs nothing.
func TestAtomicWriteSyncReportsAFailedRemoval(t *testing.T) {
	dir := t.TempDir()
	path := journalPath(dir, "main")
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	tmpGone := func(tmp string) {
		if err := os.Remove(tmp); err != nil {
			t.Error(err)
		}
	}
	refuse := errors.New("sharing violation")
	var tried string

	withAtomicSeams(t, &atomicTempSeams{log: log, afterClosed: tmpGone, remove: func(tmp string) error { tried = tmp; return refuse }})
	err := atomicWriteSync(path, []byte("x"))
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("want the rename error, got %v", err)
	}
	text := logs.String()
	for _, want := range []string{`level=WARN msg="palace journal temp file not removed"`, `module=palace.journal`, `operation=atomic_write`,
		`database=main`, `path=` + tried, `error="sharing violation"`, `write_error="rename `, `effect="left on disk; later journal writes use temp names of their own`} {
		if !strings.Contains(text, want) {
			t.Fatalf("WARN lacks %s:\n%s", want, text)
		}
	}
	if strings.Count(text, "level=") != 1 || !journalTempName.MatchString(filepath.Base(tried)) {
		t.Fatalf("want exactly one WARN naming a journal temp (%s):\n%s", tried, text)
	}

	var quiet syncBuffer
	log = slog.New(slog.NewTextHandler(&quiet, nil))
	withAtomicSeams(t, &atomicTempSeams{log: log, afterClosed: tmpGone, remove: func(tmp string) error { return &fs.PathError{Op: "remove", Path: tmp, Err: fs.ErrNotExist} }})
	if err := atomicWriteSync(path, []byte("x")); err == nil {
		t.Fatal("rename of a vanished temp succeeded")
	}
	withAtomicSeams(t, &atomicTempSeams{log: log, afterClosed: tmpGone})
	if err := atomicWriteSync(path, []byte("x")); err == nil {
		t.Fatal("rename of a vanished temp succeeded")
	}
	if quiet.String() != "" {
		t.Fatalf("a temp already gone logged:\n%s", quiet.String())
	}
}

// TestAtomicWriteSyncIgnoresAStaleFixedNameTemp: what the old fixed temp name
// (<db>.gob.wal.tmp) left behind, here a directory nothing can write to,
// cannot block a write; the old name is not used.
func TestAtomicWriteSyncIgnoresAStaleFixedNameTemp(t *testing.T) {
	dir := t.TempDir()
	path := journalPath(dir, "main")
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteSync(path, []byte("journal")); err != nil {
		t.Fatalf("a stale fixed-name temp blocked the write: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "journal" {
		t.Fatalf("journal = %q, %v", got, err)
	}
}
