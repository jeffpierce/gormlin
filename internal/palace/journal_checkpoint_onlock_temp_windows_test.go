//go:build windows && !palacescale

package palace

// journal_checkpoint_onlock_temp_windows_test.go - the reviewer's witness for
// the on-lock checkpoint: another process (an antivirus scanner, an indexer)
// opens the checkpoint's temp without delete sharing before its rename. The
// rename fails and so does the removal; that is the unchanged failure ERROR
// plus one WARN with the real error, and the next on-lock checkpoint writes a
// temp of its own and commits. (With the old fixed <db>.gob.tmp it failed the
// same way, forever.)

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

type heldTemp struct {
	handle windows.Handle
	path   string
}

var onLockHeldWarnLine = regexp.MustCompile(`level=WARN msg="palace checkpoint temp file not removed" module=palace ` +
	`operation=checkpoint database=main trigger=copy_forward path=\S+ error="remove \S+: The process cannot access the file ` +
	`because it is being used by another process\." effect="left on disk; later checkpoints use new temp names; removed at the next Open"`)

// holdFirstTemp opens the first main.*.tmp that appears in dir the way a
// scanner does (read and write sharing, no delete sharing) and returns its
// handle and path through the channel.

func holdFirstTemp(dir string, stop <-chan struct{}) <-chan heldTemp {
	out := make(chan heldTemp, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			found, _ := filepath.Glob(filepath.Join(dir, "main.*.tmp"))
			for _, path := range found {
				name, err := windows.UTF16PtrFromString(path)
				if err != nil {
					continue
				}
				handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
					nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
				if err == nil {
					out <- heldTemp{handle: handle, path: path}
					return
				}
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	return out
}

// TestOnLockCheckpointTempHeldOpenAtRename: the first copy_forward's temp is
// held open, so its rename fails: ERROR as before, one WARN naming the temp
// with the sharing error, the old snapshot and journal intact. The second
// copy_forward commits through a fresh temp while the first is still held.
func TestOnLockCheckpointTempHeldOpenAtRename(t *testing.T) {
	store, dir, logs := stateTestStore(t)
	setCheckpointFloor(store, 1<<40) // no off-lock checkpoint competes for the poller
	id := engineTestSave(t, store, "save", "big", strings.Repeat("x", 1<<20))
	stop := make(chan struct{})
	var stopOnce sync.Once
	stopPoller := func() { stopOnce.Do(func() { close(stop) }) }
	held := holdFirstTemp(dir, stop)
	t.Cleanup(stopPoller)

	firstErr := onLockCopyForward(store, "held", id)
	var leftover heldTemp
	select {
	case leftover = <-held:
	case <-time.After(5 * time.Second):
		stopPoller()
		t.Fatalf("the poller never held a temp (copy_forward err %v):\n%s", firstErr, checkpointLines(logs.String()))
	}
	stopPoller()
	released := false
	t.Cleanup(func() {
		if !released {
			_ = windows.CloseHandle(leftover.handle)
		}
	})
	if firstErr == nil {
		t.Fatalf("a copy_forward whose temp was held open at the rename succeeded:\n%s", checkpointLines(logs.String()))
	}
	text := logs.String()
	if !strings.Contains(text, `level=ERROR msg="palace checkpoint failed"`) || !strings.Contains(text, "trigger=copy_forward off_lock=false") ||
		!strings.Contains(text, "rename ") {
		t.Fatalf("want the unchanged failure ERROR naming the rename:\n%s", checkpointLines(text))
	}
	if n := strings.Count(text, "palace checkpoint temp file not removed"); n != 1 ||
		!onLockHeldWarnLine.MatchString(text) ||
		!strings.Contains(text, filepath.Base(leftover.path)) {
		t.Fatalf("want one WARN naming the held temp and the sharing error (got %d):\n%s", n, checkpointLines(text))
	}
	if !checkpointTempName.MatchString(filepath.Base(leftover.path)) {
		t.Fatalf("the held temp %s is not a per-attempt name", filepath.Base(leftover.path))
	}

	if err := onLockCopyForward(store, "next", id); err != nil {
		t.Fatalf("the next on-lock checkpoint failed with the first temp still held: %v\n%s", err, checkpointLines(logs.String()))
	}
	if temps := globCheckpointTemps(t, dir); len(temps) != 1 || temps[0] != leftover.path {
		t.Fatalf("want only the held leftover on disk, found %v", temps)
	}
	if err := windows.CloseHandle(leftover.handle); err != nil {
		t.Fatal(err)
	}
	released = true
	if err := removeCheckpointTemp(leftover.path); err != nil {
		t.Fatalf("the released leftover cannot be removed: %v", err)
	}
	t.Logf("leftover %s\n%s", filepath.Base(leftover.path), checkpointLines(logs.String()))
}
