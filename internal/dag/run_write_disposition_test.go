package dag

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The current call's marker must not inherit an earlier attempted marker.
func TestDAGWriteDispositionUsesCurrentCall(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	other := &runDoc{RunID: "other", State: "running", CreatedAt: now()}
	if err = s.persist(other); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run, "other": other}}
	prior := &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("earlier uncertain write")}
	err = s.mutate("run", func(*runDoc) error { return prior })
	outer, ok := err.(*runWriteDispositionError)
	if !ok || outer.RunID != "run" || outer.AttemptedHere || !errors.Is(err, prior) {
		t.Fatalf("nested earlier attempt changed current disposition: %#v", err)
	}
	name, err := h.Files.Path("jobs/dag/run.json")
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "saved-run.json")
	if err = os.Rename(name, backup); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	priorRevision := s.catalogRevision()
	// An unreadable retained envelope is rejected before writer entry.
	err = s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil })
	outer, ok = err.(*runWriteDispositionError)
	if !ok || outer.AttemptedHere || outer.Cause == nil {
		t.Fatalf("preflight failure was not classified as no write: %#v", err)
	}
	if s.catalogRevision() != priorRevision {
		t.Fatal("preflight failure changed the local catalog epoch")
	}
	if err = os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(backup, name); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		t.Skip("the remaining writer-entry witness uses Windows sharing semantics")
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	// Windows denies the replacement probe when this valid file is open.
	// Jobs has entered its writer, but the denial occurs before rename. The outcome is
	// settled at once by reading the file back: it still holds the old body, so the
	// write did not land, the cached run is unchanged, and the run is not poisoned.
	err = s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil })
	outer, ok = err.(*runWriteDispositionError)
	if !ok || outer.RunID != "run" || outer.AttemptedHere || outer.Cause == nil {
		t.Fatalf("a write settled by reload must report no unknown outcome: %#v", err)
	}
	if run.State != "running" {
		t.Fatal("failed write changed cached projection")
	}
	if err = s.read("run", func(r *runDoc) error {
		if r.State != "running" {
			t.Error("the run was not carried on from what is on disk")
		}
		return nil
	}); err != nil {
		t.Fatalf("a run whose write was settled by reload was refused: %v", err)
	}
	if err = s.read("other", func(*runDoc) error { return nil }); err != nil {
		t.Fatalf("unrelated exact run was blocked: %v", err)
	}
	if err = s.readAll(func([]*runDoc) error { return nil }); err != nil {
		t.Fatalf("an earlier unconfirmed write made the catalog unavailable: %v", err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil }); err != nil {
		t.Fatalf("the run could not be written after its outcome was settled by reload: %v", err)
	}
}
