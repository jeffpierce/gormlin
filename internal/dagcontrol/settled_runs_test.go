package dagcontrol

import (
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A finished run is visited again only when its record changes; a run that is
// not finished is visited on every pass.
func TestFinishedRunIsNotVisitedAgainUntilItChanges(t *testing.T) {
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	done := seam.DAGRunSummary{RunID: "done", State: "completed", Revision: 7}
	if s.settledRun(done) {
		t.Fatal("a finished run was skipped before any pass over it succeeded")
	}
	s.noteSettled(done)
	if !s.settledRun(done) {
		t.Fatal("an unchanged finished run was visited again")
	}
	changed := done
	changed.Revision = 8
	if s.settledRun(changed) {
		t.Fatal("a finished run whose record changed was skipped")
	}
	live := seam.DAGRunSummary{RunID: "live", State: "running", Revision: 3}
	s.noteSettled(live)
	if s.settledRun(live) {
		t.Fatal("a run that is not finished was skipped")
	}
	reopened := done
	reopened.State = "running"
	s.noteSettled(reopened)
	if s.settledRun(done) {
		t.Fatal("a run that stopped being finished stayed settled")
	}
}
