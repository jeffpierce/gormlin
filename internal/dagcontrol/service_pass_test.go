package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A pass run after the service closed ends cancelled, never completed, whether
// the scan failed under the closed context or returned an empty page.
func TestPassAfterCloseEndsCancelled(t *testing.T) {
	s, out, _ := eventService(t, nil)
	s.Close()
	before := len(out.unitLines(unitDAGPass))
	s.tick("synthetic_after_close")
	lines := out.unitLines(unitDAGPass)
	if len(lines) != before+1 {
		t.Fatalf("want one more dag.pass event, got %d after %d", len(lines), before)
	}
	line := lines[len(lines)-1]
	t.Logf("emitted: %s", line)
	requireFields(t, line, "woken_by=synthetic_after_close", "outcome=cancelled", "cancelled_at=")
	if strings.Contains(line, "outcome=completed") || strings.Contains(line, "runs_held") {
		t.Fatalf("closed pass: %s", line)
	}
}

// A hold cut short by the service closing is not recorded, so it is not
// counted; a pass with an interrupted run ends cancelled with effect unknown.
func TestDiscardedHoldIsNotCounted(t *testing.T) {
	s := &Service{cfg: Config{Logger: slog.New(slog.DiscardHandler)}, holds: map[seam.OpaqueID]holdState{}}
	if s.hold("run-synthetic", "running", "source_reconcile", fmt.Errorf("reconcile: %w", context.Canceled), time.Millisecond) {
		t.Fatal("a cancelled stage was recorded as a hold")
	}
	if len(s.holds) != 0 {
		t.Fatalf("holds = %v", s.holds)
	}
	if !s.hold("run-synthetic", "running", "source_reconcile", errors.New("synthetic reconcile failure"), time.Millisecond) {
		t.Fatal("a failed stage was not recorded")
	}

	settle := func(remaining int, interrupted, cancelled bool) string {
		ran := runResult{interrupted: interrupted}
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitDAGPass, Module: seam.ModuleDAG})
		settlePass(unit, remaining, ran, cancelled)
		unit.End(nil)
		t.Logf("emitted: %s", strings.TrimSpace(buf.String()))
		return buf.String()
	}
	requireFields(t, settle(admissionsPerScan, true, false), "outcome=cancelled", "effect_state=unknown")
	requireFields(t, settle(admissionsPerScan-1, false, true), "outcome=cancelled", "effect_state=committed")
	requireFields(t, settle(admissionsPerScan, false, false), "outcome=completed", "effect_state=observed")
}

// passUnit runs f against one dag.pass unit and returns every record the
// logger wrote, the pass event last.
func passUnit(t *testing.T, s *Service, f func(*diag.Unit)) string {
	t.Helper()
	var buf bytes.Buffer
	s.cfg.Logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_, unit := diag.StartUnit(context.Background(), s.cfg.Logger, diag.UnitSpec{Kind: unitDAGPass, Module: seam.ModuleDAG})
	f(unit)
	unit.End(nil)
	t.Logf("emitted:\n%s", strings.TrimSpace(buf.String()))
	return buf.String()
}

// A dependency reservation the store wrote but could not read back holds the
// run and leaves the pass event unknown, never completed/observed, with the
// stage that failed counted.
func TestUnconfirmedReservationKeepsThePassUncertain(t *testing.T) {
	unconfirmed := fmt.Errorf("advance: %w", errors.Join(
		seam.TypedError{Code: seam.CodeDAGHeld, Message: "synthetic unconfirmed reservation", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_write_unconfirmed"}},
		errors.New("synthetic read-back failure")))
	run := seam.DAGRunSummary{RunID: "run-synthetic", State: "running"}
	// dependency_admission is Advance's reservation; transient_retry is the automatic retry, whose
	// unconfirmed save the store now hands back (dag/transient_retry_run.go transientStartUnsettled).
	for _, stage := range []string{"dependency_admission", "transient_retry"} {
		s := &Service{holds: map[seam.OpaqueID]holdState{}}
		out := passUnit(t, s, func(unit *diag.Unit) {
			ran := s.recordRun(unit, run, stage, unconfirmed, time.Now(), true)
			settlePass(unit, admissionsPerScan, ran, false)
		})
		requireFields(t, out, "DAG reconciliation held", "stage="+stage, "unit_kind=dag.pass", "outcome=unknown", "effect_state=unknown", "store_write=unconfirmed",
			"counts.runs_held=1", "counts.runs_write_unconfirmed=1", "counts.runs_write_unconfirmed."+stage+"=1", "cause.type=run_write_unconfirmed")
		if _, held := s.holds[run.RunID]; !held {
			t.Fatal("the run was not held")
		}
		if strings.Contains(out, "outcome=completed") || strings.Contains(out, "effect_state=observed") {
			t.Fatalf("an unconfirmed save read as a clean pass: %s", out)
		}
	}

	other := &Service{holds: map[seam.OpaqueID]holdState{}}
	plain := passUnit(t, other, func(unit *diag.Unit) {
		ran := other.recordRun(unit, run, "dependency_admission", errors.New("synthetic refusal"), time.Now(), true)
		settlePass(unit, admissionsPerScan, ran, false)
	})
	requireFields(t, plain, "outcome=completed", "effect_state=observed", "counts.runs_held=1")
	if strings.Contains(plain, "store_write") || strings.Contains(plain, "runs_write_unconfirmed") {
		t.Fatalf("a plain hold was marked unconfirmed: %s", plain)
	}
}

// A real scan failure while the service closes keeps its cause; only the
// service's own cancellation reaching the scan ends the pass cancelled.
func TestScanFailureWhileClosingKeepsItsCause(t *testing.T) {
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	closing := &Service{ctx: closed}
	failed := passUnit(t, closing, func(unit *diag.Unit) { closing.settleScanFailure(unit, errors.New("synthetic registry read failure")) })
	requireFields(t, failed, "DAG discovery unavailable", "outcome=held", "effect_state=none", "held_at=scan", "closing=true", "synthetic registry read failure")
	if strings.Contains(failed, "outcome=cancelled") {
		t.Fatalf("a scan failure read as cancellation: %s", failed)
	}
	s := &Service{ctx: closed}
	stopped := passUnit(t, s, func(unit *diag.Unit) { s.settleScanFailure(unit, fmt.Errorf("scan: %w", context.Canceled)) })
	requireFields(t, stopped, "outcome=cancelled", "effect_state=none", "cancelled_at=scan")
	if strings.Contains(stopped, "DAG discovery unavailable") {
		t.Fatalf("a cancelled scan reported a discovery failure: %s", stopped)
	}
}
