package jobfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

type stampClock struct{ now time.Time }

func (c *stampClock) Now() time.Time { return c.now }

func stampStore(t *testing.T) (*Store, *stampClock, string) {
	t.Helper()
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	clock := &stampClock{now: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}
	s.UseClock(clock.Now)
	return s, clock, root
}

func writeDone(t *testing.T, s *Store, id string) Job {
	t.Helper()
	if err := s.Write(Job{ID: id, Kind: "command", State: StateDone, Body: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	job, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func deleteArchivedBefore(t *testing.T, s *Store, job Job, before time.Time) error {
	t.Helper()
	verification, err := s.BeginDeleteVerification(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	notify, err := verification.CommitArchived(job, "test", before)
	if notify != nil {
		notify()
	}
	return err
}

// Every move into the archive records its own time, a move back removes it, and a second archive records a new one.
func TestArchiveRecordsWhenAndUnarchiveClearsIt(t *testing.T) {
	s, clock, root := stampStore(t)
	writeDone(t, s, "a")
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	first, err := s.ArchivedAt(context.Background(), "a")
	if err != nil || !first.Equal(clock.now) {
		t.Fatalf("archived at %v (%v), want %v", first, err, clock.now)
	}
	clock.now = clock.now.Add(48 * time.Hour)
	if err = s.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(filepath.Join(root, s.archivedHome("command", "a"), "a"+ArchiveStampExt)); statErr == nil {
		t.Fatal("the archive time was kept after the job was restored")
	}
	if _, err = s.ArchivedAt(context.Background(), "a"); !errors.Is(err, ErrNotArchived) {
		t.Fatalf("a restored job reports an archive time: %v", err)
	}
	clock.now = clock.now.Add(48 * time.Hour)
	if err = s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	second, err := s.ArchivedAt(context.Background(), "a")
	if err != nil || !second.Equal(clock.now) || !second.After(first) {
		t.Fatalf("a second archive kept the first archive's time: %v then %v (%v)", first, second, err)
	}
	// A repeat of the archive of an archived job finishes what is left; it is not a new archive.
	clock.now = clock.now.Add(24 * time.Hour)
	if err = s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.ArchivedAt(context.Background(), "a"); !again.Equal(second) {
		t.Fatalf("a repeat of the archive moved its time: %v", again)
	}
}

// The delete commits only for a job that is archived right now and was archived before the cutoff: decided under the placement lock.
func TestCommitArchivedDecidesUnderTheLock(t *testing.T) {
	s, clock, root := stampStore(t)
	job := writeDone(t, s, "a")
	if err := deleteArchivedBefore(t, s, job, clock.now.Add(time.Hour)); !errors.Is(err, ErrNotArchived) {
		t.Fatalf("an active job = %v, want ErrNotArchived", err)
	}
	if _, err := s.Read("a"); err != nil {
		t.Fatalf("an active job was removed: %v", err)
	}
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	job, _, _ = s.ReadRetained("a")
	if err := deleteArchivedBefore(t, s, job, clock.now); !errors.Is(err, ErrArchivedTooRecently) { // archived at exactly the cutoff is not before it
		t.Fatalf("archived at the cutoff = %v, want ErrArchivedTooRecently", err)
	}
	if err := os.Remove(filepath.Join(root, s.archivedHome("command", "a"), "a"+ArchiveStampExt)); err != nil {
		t.Fatal(err)
	}
	if err := deleteArchivedBefore(t, s, job, clock.now.Add(time.Hour)); !errors.Is(err, ErrArchiveAgeUnknown) {
		t.Fatalf("an archive with no time = %v, want ErrArchiveAgeUnknown", err)
	}
	if _, _, err := s.ReadRetained("a"); err != nil {
		t.Fatalf("a refused delete removed the job: %v", err)
	}
	if err := s.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(31 * 24 * time.Hour)
	job, _, _ = s.ReadRetained("a")
	if err := deleteArchivedBefore(t, s, job, clock.now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("an archive older than the cutoff was refused: %v", err)
	}
	if _, _, err := s.ReadRetained("a"); !IsMissing(err) {
		t.Fatalf("the job is still there: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, s.archivedHome("command", "a"), "a"+ArchiveStampExt)); statErr == nil {
		t.Fatal("the archive time outlived the job")
	}
}

// The boot-time quota reads the hot home only: archived envelopes are named, counted and never opened.
func TestScanRetainedHotNeverOpensTheArchive(t *testing.T) {
	s, _, _ := stampStore(t)
	for _, id := range []string{"hot1", "hot2", "old1", "old2", "old3"} {
		writeDone(t, s, id)
	}
	for _, id := range []string{"old1", "old2", "old3"} {
		if err := s.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	var visited []string
	_, counts, err := s.ScanRetainedHot(context.Background(), "command", func(e RetainedEntry) error {
		if e.Archived {
			t.Errorf("an archived envelope was visited: %s", e.ID)
		}
		visited = append(visited, e.ID)
		return nil
	})
	if err != nil || len(visited) != 2 || counts.ArchivedSkipped != 3 || counts.Listed != 2 {
		t.Fatalf("visited %v, counts %+v, %v", visited, counts, err)
	}
	ids, err := s.ArchivedIDs(context.Background(), "")
	if err != nil || len(ids) != 3 {
		t.Fatalf("archived ids: %v %v", ids, err)
	}
}

func TestArchiveStampsListsStampedAndCountsTheRest(t *testing.T) {
	s, clock, root := stampStore(t)
	writeDone(t, s, "a")
	writeDone(t, s, "legacy")
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("legacy"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, s.archivedHome("command", "legacy"), "legacy"+ArchiveStampExt)); err != nil {
		t.Fatal(err)
	}
	rows, unstamped, err := s.ArchiveStamps(context.Background())
	if err != nil || len(rows) != 1 || rows[0].ID != "a" || !rows[0].At.Equal(clock.now) || unstamped != 1 {
		t.Fatalf("stamps %+v unstamped %d: %v", rows, unstamped, err)
	}
}
