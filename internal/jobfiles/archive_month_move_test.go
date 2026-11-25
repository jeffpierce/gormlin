package jobfiles

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Ruling gormlin:198: jobs an earlier version archived flat are filed into the month of their last activity at the
// next start, every reader finds them before and after, and a month folder a person deletes by hand just leaves the
// lists (no error, no leftover row).
func TestFlatArchiveIsFiledByMonthAndAMonthFolderCanBeDeletedByHand(t *testing.T) {
	s, _, root := stampStore(t)
	october := time.Date(2026, 10, 15, 12, 0, 0, 0, time.Local)
	november := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	flat := filepath.Join(root, filepath.FromSlash(KindArchiveFolder("child")))
	if err := os.MkdirAll(flat, 0o700); err != nil {
		t.Fatal(err)
	}
	for id, at := range map[string]time.Time{"old": october, "new": november} {
		job := Job{ID: id, Kind: "child", State: StateDone, CreatedAt: november, UpdatedAt: at}
		if id == "old" {
			job.UpdatedAt = time.Time{}
		}
		raw, _ := json.Marshal(job)
		if err := os.WriteFile(filepath.Join(flat, id+".json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(flat, id+LogExt), []byte("output"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The previous process moved the stamp but stopped before renaming the envelope.
	oldStamp := KindArchiveMonthFolder("child", MonthOf(october)) + "/old" + ArchiveStampExt
	if err := s.files.WriteJSON(oldStamp, archiveStamp{ArchivedAt: october}); err != nil {
		t.Fatal(err)
	}
	if _, placement, err := s.ReadArchived(context.Background(), "old"); err != nil || placement.Month != MonthOf(october) || !placement.ArchivedAt.Equal(october) {
		t.Fatalf("the split archive's month and date before the move: %+v %v", placement, err)
	}
	report, err := s.MoveArchiveIntoMonths(context.Background(), "command")
	if err != nil || report.Moved != 2 || report.Months[MonthOf(october)] != 1 || report.Months[MonthOf(november)] != 1 {
		t.Fatalf("move report %+v: %v", report, err)
	}
	for id, at := range map[string]time.Time{"old": october, "new": november} {
		month := filepath.Join(flat, MonthOf(at))
		for _, ext := range []string{".json", LogExt} {
			if _, err := os.Stat(filepath.Join(month, id+ext)); err != nil {
				t.Fatalf("%s%s not in its month folder: %v", id, ext, err)
			}
		}
		if _, archived, err := s.ReadRetained(id); err != nil || !archived {
			t.Fatalf("%s after the move: archived=%v %v", id, archived, err)
		}
	}
	if again, err := s.MoveArchiveIntoMonths(context.Background()); err != nil || again.Listed != 0 || again.AlreadyMonthly != 2 {
		t.Fatalf("a second pass found %+v: %v", again, err)
	}
	if err := os.RemoveAll(filepath.Join(flat, MonthOf(october))); err != nil { // a person deletes a month by hand
		t.Fatal(err)
	}
	ids, err := s.ArchivedIDs(context.Background(), "")
	if err != nil || len(ids) != 1 || ids[0] != "new" {
		t.Fatalf("archived ids after the hand delete: %v %v", ids, err)
	}
	if _, _, err := s.ReadRetained("old"); !IsMissing(err) {
		t.Fatalf("a job of the deleted month reads as %v, want missing", err)
	}
	if groups, total, err := s.ListOrphanSidecars(10); err != nil || total != 0 {
		t.Fatalf("leftovers after the hand delete: %+v %d %v", groups, total, err)
	}
	if rows, _, err := s.ArchiveStamps(context.Background()); err != nil || len(rows) != 0 {
		t.Fatalf("stamps after the hand delete: %+v %v", rows, err)
	}
}
