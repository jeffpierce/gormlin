package dagcontrol

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A run held past wedgedAfter is broken, not about to break: one ERROR, then
// an INFO when it advances again (gormlin_bugs:547, run 1947018d sat
// "running" 30+ minutes after stop_run with a single WARN).
func TestRunHeldPastItsBoundIsAnErrorOnceThenRecovers(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	err := seam.TypedError{Code: seam.CodeDAGHeld, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "admission_effect_unconfirmed"}}
	for i := 0; i < 3; i++ {
		s.hold("run-wedged", "running", "admission_recovery", err, time.Second)
	}
	if strings.Count(out.String(), "level=WARN") != 1 || strings.Contains(out.String(), "level=ERROR") {
		t.Fatalf("a fresh hold is a warning, not yet broken: %s", out.String())
	}
	state := s.holds["run-wedged"]
	state.first = time.Now().Add(-wedgedAfter)
	s.holds["run-wedged"] = state
	s.hold("run-wedged", "running", "admission_recovery", err, time.Second)
	s.hold("run-wedged", "running", "admission_recovery", err, time.Second)
	if strings.Count(out.String(), "level=ERROR") != 1 || !strings.Contains(out.String(), "DAG run wedged") {
		t.Fatalf("a hold past its bound did not write exactly one ERROR: %s", out.String())
	}
	s.recoverHold("run-wedged")
	if !strings.Contains(out.String(), "DAG reconciliation recovered") {
		t.Fatalf("recovery after the wedge is not recorded: %s", out.String())
	}
}
