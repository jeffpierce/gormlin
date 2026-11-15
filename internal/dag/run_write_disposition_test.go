package dag

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The current call's marker must not inherit an earlier attempted marker.
func TestDAGWriteDispositionUsesCurrentCall(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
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
	name, err := h.Files.Path("jobs/run.json")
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
	// Jobs has entered its writer, but the denial occurs before rename; this
	// witnesses the conservative attempted classification, not a saved write.
	err = s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil })
	outer, ok = err.(*runWriteDispositionError)
	if !ok || outer.RunID != "run" || !outer.AttemptedHere || outer.Cause == nil {
		t.Fatalf("entered write was not marked uncertain: %#v", err)
	}
	if run.State != "running" {
		t.Fatal("failed write changed cached projection")
	}
	if s.catalogRevision() <= priorRevision {
		t.Fatal("unconfirmed state did not advance the local catalog epoch")
	}
	if err = s.read("run", func(*runDoc) error { t.Error("unconfirmed run was exposed"); return nil }); err == nil {
		t.Fatal("unconfirmed run read was accepted")
	}
	err = s.mutate("run", func(*runDoc) error { t.Error("unconfirmed run was overwritten"); return nil })
	if subsequent, ok := err.(*runWriteDispositionError); !ok || subsequent.AttemptedHere {
		t.Fatalf("prior uncertainty was not held before this writer: %#v", err)
	}
	if err = s.read("other", func(*runDoc) error { return nil }); err != nil {
		t.Fatalf("unrelated exact run was blocked: %v", err)
	}
	if err = s.readAll(func([]*runDoc) error { t.Error("incomplete catalog was exposed"); return nil }); err == nil {
		t.Fatal("unknown run was silently omitted from catalog")
	}
}

func TestDAGUnknownWriteCapacityRefusesBeforeWriter(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "safe", State: "running", CreatedAt: now()}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"safe": run}, writeUnknown: make(map[seam.OpaqueID]bool)}
	for i := 0; i < maxUnknownRunWrites; i++ {
		s.reg.writeUnknown[seam.OpaqueID(fmt.Sprintf("unknown-%d", i))] = true
	}
	err = s.mutate("safe", func(r *runDoc) error { r.State = "held"; return nil })
	outer, ok := err.(*runWriteDispositionError)
	if !ok || outer.AttemptedHere {
		t.Fatalf("capacity did not refuse before writer: %#v", err)
	}
	job, err := h.Jobs.Read("safe")
	if err != nil || job.State != "running" {
		t.Fatalf("capacity refusal changed job: %+v %v", job, err)
	}
	if err = s.read("safe", func(*runDoc) error { return nil }); err != nil {
		t.Fatalf("unrelated exact read failed: %v", err)
	}
}
