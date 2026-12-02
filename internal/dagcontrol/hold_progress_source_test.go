package dagcontrol

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalPolishWedgeNeedsNoWayForward(t *testing.T) {
	cases := []struct {
		name   string
		run    seam.DAGRunSummary
		err    error
		wedged bool
	}{
		{"held_for_ruling", seam.DAGRunSummary{State: seam.DAGStateHeld}, errors.New("reconcile refused while held"), false},
		{"live_worker", seam.DAGRunSummary{State: seam.DAGStateRunning, Progress: &seam.DAGTaskCounts{Active: 1}}, errors.New("reconcile refused while worker runs"), false},
		{"admission_contention", seam.DAGRunSummary{State: seam.DAGStateRunning}, seam.TypedError{Code: seam.CodeDAGHeld, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "admission_busy"}}, false},
		{"nothing_can_advance", seam.DAGRunSummary{State: seam.DAGStateRunning}, errors.New("reconciliation failed after the attempt ended"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			tc.run.RunID = seam.OpaqueID(tc.name)
			s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))},
				holds: map[seam.OpaqueID]holdState{tc.run.RunID: {first: time.Now().Add(-wedgedAfter), tries: 4, nonContentionTries: 3, warned: true}}}
			holdPass(t, s, func(unit *diag.Unit) {
				for i := 0; i < 2; i++ {
					s.recordRun(unit, tc.run, "source_reconcile", tc.err, time.Now(), true)
				}
			})
			wedges := strings.Count(out.String(), "DAG run wedged: not advanced past its bound")
			if (tc.wedged && wedges != 1) || (!tc.wedged && wedges != 0) || s.holds[tc.run.RunID].wedged != tc.wedged {
				t.Fatalf("wedges=%d, recorded=%t, want %t: %s", wedges, s.holds[tc.run.RunID].wedged, tc.wedged, out.String())
			}
		})
	}
}
