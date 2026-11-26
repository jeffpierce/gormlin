package conversation

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func pinTestHome(t *testing.T, ids ...string) *TranscriptFiles {
	t.Helper()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		lockTestConversation(t, files, id)
	}
	return files
}

// A pin that is waiting for one conversation's lock holds no other
// conversation's lock: appends to every other conversation, those it has
// already pinned and those it has not reached, finish while it waits. The
// old pin took every lock before it measured anything and failed this.
func TestPinWaitingOnOneConversationDoesNotBlockTheOthers(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	files := pinTestHome(t, ids...)
	release := files.lockConv("e", "test_holder")
	made := make(chan error, 1)
	go func() { _, err := pinWorkReplayHome(files); made <- err }()
	time.Sleep(100 * time.Millisecond) // let the pin reach the held conversation
	for _, id := range ids {
		if id == "e" {
			continue
		}
		finishWithin(t, 5*time.Second, "append to "+id+" while a pin waits on e", func() {
			if err := files.AppendFact(context.Background(), id, "synthetic_change", map[string]bool{"changed": true}); err != nil {
				t.Errorf("append to %s: %v", id, err)
			}
		})
	}
	select {
	case err := <-made:
		t.Fatalf("the pin finished while e was locked: %v", err)
	default:
	}
	release()
	select {
	case err := <-made:
		if err != nil {
			t.Fatalf("pin: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pin did not finish after e was released")
	}
}

// Restoring a transcript between the listing of the active home and of the
// archive leaves it in neither listing. A pin that trusted its listings would
// pin a home without it, and a scan of that pin would call a command it
// holds absent. The pin starts over and has it.
func TestPinRestartsWhenATranscriptIsRestoredBetweenTheListings(t *testing.T) {
	files := pinTestHome(t, "a", "b", "c")
	if err := files.moveToArchive("b"); err != nil {
		t.Fatal(err)
	}
	fired := 0
	pinAfterHomeListing = func(dir string) {
		if dir == files.root && fired == 0 {
			fired++
			if err := files.moveFromArchive("b"); err != nil {
				t.Errorf("restore: %v", err)
			}
		}
	}
	defer func() { pinAfterHomeListing = nil }()
	pin, err := pinWorkReplayHome(files)
	if err != nil {
		t.Fatal(err)
	}
	if fired != 1 {
		t.Fatalf("the restore ran %d times", fired)
	}
	if len(pin.byID) != 3 {
		t.Fatalf("pinned %d transcripts, want 3: a restored transcript was missed", len(pin.byID))
	}
	if want := fmt.Sprint(files.root); pin.byID["b"].path == "" || pin.inDir[want] != 3 {
		t.Fatalf("b pinned at %q, active home holds %d", pin.byID["b"].path, pin.inDir[want])
	}
}

// Archiving a transcript after the active home was listed puts it in both
// listings. It is pinned once, where it now is, and the pin is not refused as
// ambiguous.
func TestPinTakesATranscriptArchivedBetweenTheListingsOnce(t *testing.T) {
	files := pinTestHome(t, "a", "b", "c")
	fired := 0
	pinAfterHomeListing = func(dir string) {
		if dir == files.root && fired == 0 {
			fired++
			if err := files.moveToArchive("b"); err != nil {
				t.Errorf("archive: %v", err)
			}
		}
	}
	defer func() { pinAfterHomeListing = nil }()
	pin, err := pinWorkReplayHome(files)
	if err != nil {
		t.Fatalf("an archive between the listings refused the pin: %v", err)
	}
	month := filepath.Dir(mustArchivePath(t, files, "b")) // the archive's month folder (transcript_archive_months.go)
	if len(pin.byID) != 3 || pin.inDir[month] != 1 || pin.inDir[files.root] != 2 {
		t.Fatalf("pinned %d (active %d, archived %d), want 3 (2, 1)", len(pin.byID), pin.inDir[files.root], pin.inDir[month])
	}
	if pin.byID["b"].path != mustArchivePath(t, files, "b")+gzSuffix {
		t.Fatalf("b pinned at %q, not in the archive", pin.byID["b"].path)
	}
}

func mustArchivePath(t *testing.T, files *TranscriptFiles, id string) string {
	t.Helper()
	path, err := files.archivePath(id)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Appends never restart a pin: the pin is made while another conversation
// streams.
func TestPinIgnoresAppendsWhileItIsMade(t *testing.T) {
	files := pinTestHome(t, "a", "b")
	pinAfterHomeListing = func(dir string) {
		if err := files.AppendFact(context.Background(), "a", "synthetic_change", map[string]bool{"changed": true}); err != nil {
			t.Errorf("append: %v", err)
		}
	}
	defer func() { pinAfterHomeListing = nil }()
	before := placementCounter(files).Load()
	if _, err := pinWorkReplayHome(files); err != nil {
		t.Fatal(err)
	}
	if placementCounter(files).Load() != before {
		t.Fatal("an append counted as a placement change")
	}
}
