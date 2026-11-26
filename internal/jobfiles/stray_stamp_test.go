package jobfiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A person deletes an archived job's <id>.json by hand and leaves its stamps (ruling gormlin:198; observed in the
// harness as a storage sweep failing on it every pass). The leftover list shows the stamps, the sweep's listing never
// names the job and removes them, and the job that still has its envelope is untouched.
func TestStampsOfAHandDeletedJobAreLeftoversAndTheSweepListingRemovesThem(t *testing.T) {
	s, _, root := stampStore(t)
	for _, id := range []string{"kept", "gone", "back"} {
		writeDone(t, s, id)
		if err := s.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Unarchive("back"); err != nil { // leaves jobs/command/back.restored
		t.Fatal(err)
	}
	archive, active := filepath.Join(root, s.archivedHome("command", "gone")), filepath.Join(root, KindFolder("command"))
	for _, path := range []string{filepath.Join(archive, "gone.json"), filepath.Join(active, "back.json")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	groups, total, err := s.ListOrphanSidecars(10)
	if err != nil || total != 2 || groups[0].ID != "back" || groups[1].ID != "gone" {
		t.Fatalf("leftovers %+v total %d: %v", groups, total, err)
	}
	rows, unstamped, err := s.ArchiveStamps(context.Background())
	if err != nil || len(rows) != 1 || rows[0].ID != "kept" || unstamped != 0 {
		t.Fatalf("stamps %+v unstamped %d: %v", rows, unstamped, err)
	}
	for _, path := range []string{filepath.Join(archive, "gone"+ArchiveStampExt), filepath.Join(active, "back"+restoreStampExt)} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("%s was not removed: %v", path, statErr)
		}
	}
	if _, statErr := os.Stat(filepath.Join(archive, "kept"+ArchiveStampExt)); statErr != nil {
		t.Fatalf("the stamp of a job that is still archived was removed: %v", statErr)
	}
	if _, total, err = s.ListOrphanSidecars(10); err != nil || total != 0 {
		t.Fatalf("leftovers after the sweep listing: %d %v", total, err)
	}
}
