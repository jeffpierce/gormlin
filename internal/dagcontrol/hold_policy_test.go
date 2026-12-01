package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAdmissionBusyThreeAttemptsWaitsThirtySecondsThenRecovers(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	err := seam.TypedError{Code: seam.CodeDAGHeld, Message: "admission in progress", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "admission_busy"}}
	run := seam.DAGRunSummary{RunID: "admission-contention", State: "running"}
	holdPass(t, s, func(unit *diag.Unit) {
		for i := 0; i < 3; i++ {
			s.recordRun(unit, run, "admission_recovery", err, time.Now(), true)
		}
	})
	if strings.Contains(out.String(), "DAG run is stuck") {
		t.Fatalf("three short contention attempts warned: %s", out.String())
	}
	state := s.holds[run.RunID]
	state.first = time.Now().Add(-30 * time.Second)
	s.holds[run.RunID] = state
	holdPass(t, s, func(unit *diag.Unit) {
		s.recordRun(unit, run, "admission_recovery", err, time.Now(), true)
	})
	if strings.Count(out.String(), "DAG run is stuck") != 1 {
		t.Fatalf("30-second contention outage did not warn once: %s", out.String())
	}
	// gormlin:284 (2): the one WARN names the attempt count AND the outage duration.
	if ms := outageMsOn(t, out.String(), "DAG run is stuck"); ms < 30000 {
		t.Fatalf("stuck WARN outage_ms=%d, want >= 30000", ms)
	}
	holdPass(t, s, func(unit *diag.Unit) {
		s.recordRun(unit, run, "admission_recovery", nil, time.Now(), true)
	})
	if strings.Count(out.String(), "DAG reconciliation recovered") != 1 {
		t.Fatalf("contention recovery receipt missing: %s", out.String())
	}
	if ms := outageMsOn(t, out.String(), "DAG reconciliation recovered"); ms < 30000 {
		t.Fatalf("recovered INFO outage_ms=%d, want >= 30000", ms)
	}
	t.Logf("observed WARN=%d recovered INFO=%d", strings.Count(out.String(), "DAG run is stuck"), strings.Count(out.String(), "DAG reconciliation recovered"))
}

var outageMsField = regexp.MustCompile(`outage_ms=(\d+)`)

// outageMsOn is the outage_ms of the first log line carrying msg; it fails the
// test when the line or the field is missing.
func outageMsOn(t *testing.T, logs, msg string) int64 {
	t.Helper()
	for _, line := range strings.Split(logs, "\n") {
		if !strings.Contains(line, msg) {
			continue
		}
		m := outageMsField.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("%q has no outage_ms: %s", msg, line)
		}
		ms, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			t.Fatalf("%q outage_ms: %v", msg, err)
		}
		return ms
	}
	t.Fatalf("no %q line in: %s", msg, logs)
	return 0
}

func TestNonContentionStillWarnsOnThirdAttempt(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	run := seam.DAGRunSummary{RunID: "non-contention", State: "running"}
	holdPass(t, s, func(unit *diag.Unit) {
		for i := 0; i < 3; i++ {
			s.recordRun(unit, run, "source_reconcile", errors.New("persistent refusal"), time.Now(), true)
		}
	})
	if strings.Count(out.String(), "DAG run is stuck") != 1 {
		t.Fatalf("third non-contention attempt did not warn once: %s", out.String())
	}
	t.Log("observed one WARN after three non-contention attempts")
}

func TestMixedStreakCountsOnlyNonContentionAttempts(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	run := seam.DAGRunSummary{RunID: "mixed-contention", State: "running"}
	contention := seam.TypedError{Code: seam.CodeDAGHeld, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_owner_busy"}}
	ordinary := errors.New("ordinary failure")
	holdPass(t, s, func(unit *diag.Unit) {
		for _, err := range []error{contention, ordinary, contention, ordinary} {
			s.recordRun(unit, run, "source_reconcile", err, time.Now(), true)
		}
	})
	if strings.Contains(out.String(), "DAG run is stuck") {
		t.Fatalf("contention attempts counted toward the three-failure arm: %s", out.String())
	}
	holdPass(t, s, func(unit *diag.Unit) { s.recordRun(unit, run, "source_reconcile", ordinary, time.Now(), true) })
	if strings.Count(out.String(), "DAG run is stuck") != 1 {
		t.Fatalf("third non-contention attempt in mixed streak did not warn once: %s", out.String())
	}
	t.Log("observed one WARN after three non-contention failures in a mixed streak")
}

func TestParkReceiptSurvivesFailureFlappingUntilSuccessfulPass(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	run := seam.DAGRunSummary{RunID: "park-flap", State: "running"}
	parked := seam.TypedError{Code: seam.CodeConversationMissing, Message: "parent missing"}
	holdPass(t, s, func(unit *diag.Unit) {
		s.recordRun(unit, run, "source_reconcile", parked, time.Now(), true)
		s.recordRun(unit, run, "source_reconcile", errors.New("other failure"), time.Now(), true)
		if s.skipSettledRun(run) {
			t.Fatal("held run was incorrectly skipped as settled")
		}
		s.recordRun(unit, run, "source_reconcile", parked, time.Now(), true)
	})
	if got := strings.Count(out.String(), "DAG run parked: parent conversation no longer exists"); got != 1 {
		t.Fatalf("parked receipt count=%d, want one: %s", got, out.String())
	}
	holdPass(t, s, func(unit *diag.Unit) { s.recordRun(unit, run, "source_reconcile", nil, time.Now(), true) })
	holdPass(t, s, func(unit *diag.Unit) { s.recordRun(unit, run, "source_reconcile", parked, time.Now(), true) })
	if got := strings.Count(out.String(), "DAG run parked: parent conversation no longer exists"); got != 2 {
		t.Fatalf("new outage did not get one parked receipt: %d: %s", got, out.String())
	}
	t.Logf("observed parked INFO receipts across two outages: %d", strings.Count(out.String(), "DAG run parked: parent conversation no longer exists"))
}

func TestHoldCapacityKeepsReopenedWarnedStreakOverStaleSettlement(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{},
		settled: map[seam.OpaqueID]int64{"reopened": 4}}
	old := time.Now().Add(-time.Hour)
	for i := 0; i < 4095; i++ {
		run := seam.OpaqueID(fmt.Sprintf("filler-%04d", i))
		s.holds[run] = holdState{first: old.Add(time.Duration(i) * time.Millisecond), tries: 2}
	}
	s.holds["reopened"] = holdState{first: time.Now(), tries: 3, nonContentionTries: 3, warned: true}
	run := seam.DAGRunSummary{RunID: "reopened", State: "running", Revision: 5}
	holdPass(t, s, func(unit *diag.Unit) {
		s.recordRun(unit, run, "source_reconcile", errors.New("still failing"), time.Now(), true)
		s.recordRun(unit, seam.DAGRunSummary{RunID: "replacement", State: "running"}, "source_reconcile", errors.New("new failure"), time.Now(), true)
	})
	if got := s.holds["reopened"]; got.tries != 4 || !got.warned {
		t.Fatalf("reopened warned streak was evicted: %+v", got)
	}
	if _, stale := s.settled["reopened"]; stale {
		t.Fatal("stale settlement survived observing the reopened revision")
	}
	if len(s.holds) != 4096 {
		t.Fatalf("hold count=%d, want capacity 4096", len(s.holds))
	}
	t.Logf("observed reopened streak retained: tries=%d warned=%t", s.holds["reopened"].tries, s.holds["reopened"].warned)
}

func holdPass(t *testing.T, s *Service, run func(*diag.Unit)) {
	t.Helper()
	_, unit := diag.StartUnit(context.Background(), s.cfg.Logger, diag.UnitSpec{Kind: unitDAGPass, Module: seam.ModuleDAG})
	run(unit)
	unit.End(nil)
}
