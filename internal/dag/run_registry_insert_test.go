package dag

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInsertReportsCurrentWriteDisposition(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	s.reg = registry{loaded: true, runs: make(map[seam.OpaqueID]*runDoc)}
	path, err := h.Files.Path("jobs/run.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	err = s.insert(run)
	disposition, ok := err.(*runWriteDispositionError)
	if !ok || disposition.RunID != "run" || !disposition.AttemptedHere || disposition.Cause == nil {
		t.Fatalf("writer entry was not reported: %#v", err)
	}
	if !s.reg.writeUnknown["run"] || s.reg.runs["run"] != nil {
		t.Fatal("uncertain create was not held outside the run projection")
	}
	err = s.insert(&runDoc{RunID: "other", State: "running", CreatedAt: now()})
	disposition, ok = err.(*runWriteDispositionError)
	if !ok || disposition.RunID != "other" || disposition.AttemptedHere {
		t.Fatalf("earlier catalog hold was misreported as this write: %#v", err)
	}
}
