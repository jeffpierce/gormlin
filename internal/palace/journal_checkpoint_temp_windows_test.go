//go:build windows && !palacescale

package palace

// journal_checkpoint_temp_windows_test.go - the reviewer's witness: another
// process (an antivirus scanner, an indexer) holds a checkpoint temp open
// without delete sharing when its checkpoint is abandoned. The temp cannot be
// removed; that is a WARN with the real error, and the next checkpoint (here
// Close's) writes a temp of its own and folds the journal.

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// holdWithoutDeleteSharing opens path for reading the way a scanner does:
// read and write sharing, no delete sharing.
func holdWithoutDeleteSharing(t *testing.T, path string) windows.Handle {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold %s: %v", path, err)
	}
	return handle
}

var heldTempWarnLine = regexp.MustCompile(`level=WARN msg="palace checkpoint temp file not removed" module=palace ` +
	`operation=checkpoint database=main trigger=wal_size path=\S+ error="remove \S+: The process cannot access the file ` +
	`because it is being used by another process\." effect="left on disk; later checkpoints use new temp names; removed at the next Open"`)

// TestCheckpointTempHeldOpenAtAbandon: a pin-clash abandon whose temp is held
// open. Snapshot, journal, published engine and pins stay as they were; one
// WARN names the temp and the sharing error; Close folds every state frame
// through a temp of its own; once the handle is released the leftover goes.
func TestCheckpointTempHeldOpenAtAbandon(t *testing.T) {
	store, dir, logs, _, id := cohortTrimStore(t)
	held, release := holdNextCheckpoint(store)
	stateTestEmbed(t, store, "trigger", id)
	<-held
	setCheckpointFloor(store, 1<<40)
	temps := globCheckpointTemps(t, dir)
	if len(temps) != 1 {
		t.Fatalf("want the one temp the held checkpoint encoded, found %v", temps)
	}
	leftover := temps[0]
	handle := holdWithoutDeleteSharing(t, leftover)
	released := false
	defer func() {
		if !released {
			_ = windows.CloseHandle(handle)
		}
	}()
	stateTestEmbed(t, store, "m-pinned", id) // other-embed replaces test-embed's pin: the checkpoint is abandoned
	before, beforeRecord := publishedNow(store, "main")
	pins := cohortPins(store)
	snapshot, journal := cohortFileBytes(t, filepath.Join(dir, "main.gob")), cohortFileBytes(t, journalPath(dir, "main"))
	close(release)
	store.ckpt.wg.Wait()

	if after, afterRecord := publishedNow(store, "main"); after != before || afterRecord != beforeRecord || cohortPins(store) != pins {
		t.Fatal("the abandoned checkpoint changed the published engine or the pins")
	}
	if !bytes.Equal(cohortFileBytes(t, filepath.Join(dir, "main.gob")), snapshot) || !bytes.Equal(cohortFileBytes(t, journalPath(dir, "main")), journal) {
		t.Fatal("the abandoned checkpoint changed the snapshot or the journal")
	}
	if _, err := os.Stat(leftover); err != nil {
		t.Fatalf("the held temp should still be on disk: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close with the abandoned temp held open: %v\n%s", err, checkpointLines(logs.String()))
	}
	raw := cohortFileBytes(t, journalPath(dir, "main"))
	if _, frames, _, _, err := parseJournal(raw); err != nil || len(frames) != 0 {
		t.Fatalf("Close left %d frames in the journal (%v)", len(frames), err)
	}
	text := logs.String()
	if !heldTempWarnLine.MatchString(text) || strings.Count(text, "palace checkpoint temp file not removed") != 1 ||
		!strings.Contains(text, filepath.Base(leftover)) {
		t.Fatalf("want one WARN naming the held temp and the sharing error:\n%s", checkpointLines(text))
	}
	if !strings.Contains(text, "palace checkpoint abandoned") || !strings.Contains(text, "trigger=close") {
		t.Fatalf("want the abandon INFO and the close checkpoint:\n%s", checkpointLines(text))
	}
	if !checkpointTempName.MatchString(filepath.Base(leftover)) {
		t.Fatalf("the leftover %s is not an attempt's own name", filepath.Base(leftover))
	}
	if temps := globCheckpointTemps(t, dir); len(temps) != 1 || temps[0] != leftover {
		t.Fatalf("want only the held leftover, under its own name, found %v", temps)
	}
	if got, _ := reopenedPins(t, dir); got != pins {
		t.Fatalf("pins changed across the abandon, Close and reopen:\nbefore %s\nafter  %s", pins, got)
	}

	if err := windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	released = true
	if err := removeCheckpointTemp(leftover); err != nil {
		t.Fatalf("the released leftover cannot be removed: %v", err)
	}
	t.Logf("leftover %s\n%s", filepath.Base(leftover), checkpointLines(text))
}
