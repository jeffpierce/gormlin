//go:build windows && !palacescale

package palace

// journal_store_atomic_temp_windows_test.go - another process (an antivirus
// scanner, an indexer) holds a journal temp open without delete sharing.
// holdWithoutDeleteSharing is in journal_checkpoint_temp_windows_test.go.

import (
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/windows"
)

var heldJournalTempWarn = regexp.MustCompile(`level=WARN msg="palace journal temp file not removed" module=palace\.journal ` +
	`operation=atomic_write database=main path=\S+ error="remove \S+: The process cannot access the file because it is being ` +
	`used by another process\." write_error="rename .*: The process cannot access the file because it is being used by another process\." ` +
	`effect="left on disk; later journal writes use temp names of their own and are not blocked by it"`)

// TestAtomicWriteHeldTempDoesNotBlockTheNextWriteOrClose: a scanner grabs the
// journal temp of the checkpoint's journal reset between its close and its
// rename. That write fails with the sharing violation and its temp cannot be
// removed: one WARN with the real error. The next write (Close's checkpoint)
// uses a temp of its own, so Close succeeds and the journal's state frames
// are folded.
func TestAtomicWriteHeldTempDoesNotBlockTheNextWriteOrClose(t *testing.T) {
	store, dir, _, _, _ := cohortTrimStore(t)
	var warns syncBuffer
	var held atomic.Uint64
	var heldPath string
	handle := windows.InvalidHandle
	withAtomicSeams(t, &atomicTempSeams{log: slog.New(slog.NewTextHandler(&warns, nil)), afterClosed: func(tmp string) {
		if filepath.Dir(tmp) == dir && held.Add(1) == 1 {
			heldPath, handle = tmp, holdWithoutDeleteSharing(t, tmp)
		}
	}})
	defer func() {
		if handle != windows.InvalidHandle {
			_ = windows.CloseHandle(handle)
		}
	}()

	err := store.checkpointOffLock("main", "test")
	if err == nil || !strings.Contains(err.Error(), "being used by another process") {
		t.Fatalf("want the checkpoint's journal reset to fail with the sharing violation, got %v", err)
	}
	if !heldJournalTempWarn.MatchString(warns.String()) || strings.Count(warns.String(), "level=") != 1 || !strings.Contains(warns.String(), heldPath) {
		t.Fatalf("want one WARN naming %s and the removal error:\n%s", heldPath, warns.String())
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close with a journal temp held open: %v", err)
	}
	if _, frames, _, _, err := parseJournal(cohortFileBytes(t, journalPath(dir, "main"))); err != nil || len(frames) != 0 {
		t.Fatalf("Close left %d frames in the journal (%v)", len(frames), err)
	}
	if _, err := os.Stat(heldPath); err != nil {
		t.Fatalf("the held temp should still be on disk: %v", err)
	}
	if strings.Count(warns.String(), "level=") != 1 {
		t.Fatalf("later writes logged again:\n%s", warns.String())
	}
}

// TestAtomicWriteHeldFixedNameTempDoesNotBlockClose: a <db>.gob.wal.tmp, the
// name earlier builds used, is held open when Close folds the journal. This is
// the reviewer's sighting: Close failed on the rename and left the frames.
func TestAtomicWriteHeldFixedNameTempDoesNotBlockClose(t *testing.T) {
	store, dir, _, _, _ := cohortTrimStore(t)
	stale := journalPath(dir, "main") + ".tmp"
	if err := os.WriteFile(stale, []byte("a scanner's hold"), 0o644); err != nil {
		t.Fatal(err)
	}
	handle := holdWithoutDeleteSharing(t, stale)
	defer func() { _ = windows.CloseHandle(handle) }()
	if err := store.Close(); err != nil {
		t.Fatalf("Close with %s held open: %v", filepath.Base(stale), err)
	}
	if _, frames, _, _, err := parseJournal(cohortFileBytes(t, journalPath(dir, "main"))); err != nil || len(frames) != 0 {
		t.Fatalf("Close left %d frames in the journal (%v)", len(frames), err)
	}
}
