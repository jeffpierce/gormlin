package jobfiles

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// The jobs home's lifecycle is a shared contract (Board, alerts, startup):
// archive leaves the active view, unarchive restores it, delete removes the
// files, and a running job can be neither archived nor deleted.
func TestArchiveUnarchiveDeleteKeepTheActiveViewTrue(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	t.Cleanup(func() { _ = s.Close() }) // its index is written in the background
	if err := s.Write(Job{ID: "a", Kind: "child", State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Job{ID: "b", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendJSONL(KindFolder("dag")+"/b.log", "line"); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("a"); err == nil {
		t.Fatal("a running job was archived")
	}
	if err := s.Archive("b"); err != nil {
		t.Fatal(err)
	}
	if active, _ := s.List(""); len(active) != 1 || active[0].ID != "a" {
		t.Fatalf("active after archive = %v", active)
	}
	if archived, _ := s.ListArchived(""); len(archived) != 1 || archived[0].ID != "b" {
		t.Fatalf("archived = %v", archived)
	}
	if p, _ := s.LogPath("b"); p != s.archivedHome("dag", "b")+"/b.log" {
		t.Fatalf("log path after archive = %s", p)
	}
	if err := s.Unarchive("b"); err != nil {
		t.Fatal(err)
	}
	if active, _ := s.List(""); len(active) != 2 {
		t.Fatalf("active after unarchive = %v", active)
	}
	if err := s.Delete("b", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read("b"); !IsMissing(err) {
		t.Fatalf("deleted job still readable: %v", err)
	}
	if n, err := s.MarkInterrupted(); err != nil || n != 1 {
		t.Fatalf("interrupted = %d, %v", n, err)
	}
	if job, _ := s.Read("a"); job.State != StateInterrupted || job.Cause == "" {
		t.Fatalf("job a after restart = %+v", job)
	}
}
