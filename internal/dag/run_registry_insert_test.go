package dag

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Insert reports whether this call entered the jobs writer. A refusal before
// the writer leaves the catalog usable; an entered write that failed holds the
// run outside the projection and holds later inserts behind the catalog.
func TestInsertReportsCurrentWriteDisposition(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	s.reg = registry{loaded: true, runs: make(map[seam.OpaqueID]*runDoc)}
	path, err := h.Files.Path("jobs/dag/run.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	priorRevision := s.catalogRevision()
	// An unreadable retained envelope at the run's path is refused before writer entry.
	err = s.insert(&runDoc{RunID: "run", State: "running", CreatedAt: now()})
	disposition, ok := err.(*runWriteDispositionError)
	if !ok || disposition.RunID != "run" || disposition.AttemptedHere || disposition.Cause == nil {
		t.Fatalf("preflight refusal was not reported as no write: %#v", err)
	}
	if s.reg.runs["run"] != nil || s.catalogRevision() != priorRevision {
		t.Fatal("preflight refusal changed the run projection or catalog epoch")
	}
	if err = s.insert(&runDoc{RunID: "sibling", State: "running", CreatedAt: now()}); err != nil {
		t.Fatalf("preflight refusal held an unrelated insert: %v", err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		t.Skip("the writer-entry witness uses Windows sharing semantics")
	}
	if err = s.persist(&runDoc{RunID: "run", State: "running", CreatedAt: now()}); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	// Windows denies the replacement probe while this valid file is open: the
	// writer was entered and refused before rename. The outcome is settled at once by
	// reading the file back (it still holds the first body, so the write did not land),
	// the run carries on, and nothing is poisoned: a later insert succeeds.
	priorRevision = s.catalogRevision()
	err = s.insert(&runDoc{RunID: "run", State: "running", CreatedAt: now()})
	disposition, ok = err.(*runWriteDispositionError)
	if !ok || disposition.RunID != "run" || disposition.AttemptedHere || disposition.Cause == nil {
		t.Fatalf("a write settled by reload must report no unknown outcome: %#v", err)
	}
	if s.reg.runs["run"] != nil {
		t.Fatal("a failed create entered the run projection")
	}
	if s.catalogRevision() != priorRevision {
		t.Fatal("a failed create advanced the catalog epoch")
	}
	if err = s.insert(&runDoc{RunID: "other", State: "running", CreatedAt: now()}); err != nil {
		t.Fatalf("an earlier unconfirmed write blocked an unrelated insert: %v", err)
	}
}
