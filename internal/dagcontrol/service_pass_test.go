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

func TestChildCaptureContentionWarnsOnceAfterThirdAttemptAndRecovers(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := &Service{cfg: Config{Logger: log}, holds: map[seam.OpaqueID]holdState{}}
	err := seam.TypedError{Code: seam.CodeRouteUnavailable, Retryability: seam.RetrySafeAfterBackoff,
		Message:         "A child result is being saved right now. Retry in a moment.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_capture_in_progress"}}
	for i := 0; i < 2; i++ {
		s.hold("run-synthetic", "running", "source_reconcile", err, time.Second)
	}
	if strings.Count(out.String(), "level=WARN") != 0 || strings.Count(out.String(), "level=DEBUG") != 2 {
		t.Fatalf("first two attempts were not debug only: %s", out.String())
	}
	s.hold("run-synthetic", "running", "source_reconcile", err, time.Second)
	if strings.Count(out.String(), "level=WARN") != 1 || !strings.Contains(out.String(), "DAG run is stuck") || !strings.Contains(out.String(), "cause.type=child_capture_in_progress") || !strings.Contains(out.String(), "operator_action=") {
		t.Fatalf("third attempt did not emit exactly one warning: %s", out.String())
	}
	s.hold("run-synthetic", "running", "source_reconcile", err, time.Second)
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("repeat emitted another warning: %s", out.String())
	}
	s.recoverHold("run-synthetic")
	if strings.Count(out.String(), "DAG reconciliation recovered") != 1 || !strings.Contains(out.String(), "level=INFO") {
		t.Fatalf("persistent hold recovery missing: %s", out.String())
	}
}

func TestChildCaptureContentionWarnsAtThirtySeconds(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	err := seam.TypedError{Code: seam.CodeRouteUnavailable, Retryability: seam.RetrySafeAfterBackoff,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_capture_in_progress"}}
	s.hold("run-synthetic", "running", "source_reconcile", err, time.Second)
	state := s.holds["run-synthetic"]
	state.first = time.Now().Add(-30 * time.Second)
	s.holds["run-synthetic"] = state
	s.hold("run-synthetic", "running", "source_reconcile", err, time.Second)
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("30-second outage did not emit one warning: %s", out.String())
	}
}

func TestNotDueCleanPassKeepsDependencyAdmissionOutageStreak(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	run := seam.DAGRunSummary{RunID: "run-stuck", State: "running"}
	for i := 0; i < 6; i++ {
		if !s.hold(run.RunID, string(run.State), "dependency_admission", errors.New("admission unavailable"), time.Second) {
			t.Fatal("failure was not held")
		}
		s.recordRun(nil, run, "dependency_admission", nil, time.Now(), false)
	}
	if state := s.holds[run.RunID]; state.tries != 6 || !state.warned {
		t.Fatalf("not-due pass erased hold episode: %+v", state)
	}
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("six failures with not-due clean passes must warn once: %s", out.String())
	}
}

func TestConversationMissingParksWithOneInfoReceipt(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	err := seam.TypedError{Code: seam.CodeConversationMissing, Message: "parent conversation missing"}
	run := seam.DAGRunSummary{RunID: "deleted-run", State: "completed"}
	for i := 0; i < 5; i++ {
		if s.skipSettledRun(run) {
			t.Fatal("finished run with no successful pass was marked settled")
		}
		s.hold(run.RunID, string(run.State), "source_reconcile", err, time.Second)
	}
	if !s.holds["deleted-run"].parked || strings.Count(out.String(), "DAG run parked: parent conversation no longer exists") != 1 || !strings.Contains(out.String(), "level=INFO") || strings.Contains(out.String(), "level=WARN") {
		t.Fatalf("deleted conversation hold was not silent and parked: hold=%+v logs=%s", s.holds["deleted-run"], out.String())
	}
	for i := 0; i < 4; i++ {
		s.skipSettledRun(run)
		s.hold(run.RunID, string(run.State), "source_reconcile", err, time.Second)
	}
	if strings.Count(out.String(), "DAG run parked: parent conversation no longer exists") != 1 {
		t.Fatalf("park receipt repeated for the same run: %s", out.String())
	}
}

func TestHoldStreakSurvivesCauseFlappingAndRelease(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	for i, err := range []error{errors.New("first cause"), errors.New("second cause"), errors.New("first cause")} {
		stage := "source_reconcile"
		if i == 1 {
			stage = "dependency_admission"
		}
		s.hold("flapping-run", "running", stage, err, time.Second)
	}
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("three failures across causes did not warn once: %s", out.String())
	}
	s.releaseHolds()
	if len(s.holds) != 1 || !s.holds["flapping-run"].warned {
		t.Fatalf("release erased outage episode: %+v", s.holds)
	}
	if strings.Count(out.String(), "DAG reconciliation hold released") != 0 {
		t.Fatalf("release incorrectly closed the ongoing outage: %s", out.String())
	}
	s.hold("flapping-run", "running", "source_reconcile", errors.New("third cause"), time.Second)
	if !strings.Contains(out.String(), `level=INFO msg="DAG reconciliation still held"`) || !strings.Contains(out.String(), `cause.detail="third cause"`) {
		t.Fatalf("the later failure should reach the log at INFO with its cause: %s", out.String())
	}
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("same outage warned again after release: %s", out.String())
	}
	s.recoverHold("flapping-run")
	if strings.Count(out.String(), "DAG reconciliation recovered") != 1 || !strings.Contains(out.String(), "ended_as=recovered") {
		t.Fatalf("warned outage must have one closing receipt: %s", out.String())
	}
}

func TestUnsettledFinishedRunKeepsWarningStreakAcrossPasses(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{}}
	run := seam.DAGRunSummary{RunID: "finished-run", State: "completed"}
	s.holds[run.RunID] = holdState{reason: "source_reconcile:first", first: time.Now(), tries: 2}
	_, unit := diag.StartUnit(context.Background(), s.cfg.Logger, diag.UnitSpec{Kind: unitDAGPass, Module: seam.ModuleDAG})
	defer unit.End(nil)
	for i := 0; i < 30; i++ {
		if s.skipSettledRun(run) {
			t.Fatalf("failed pass %d settled the run", i+1)
		}
		s.recordRun(unit, run, "source_reconcile", errors.New("parent still missing"), time.Now(), true)
	}
	if got := s.holds[run.RunID]; got.tries != 32 || !got.warned {
		t.Fatalf("unfinished run lost its failure streak: %+v", got)
	}
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("unfinished run warning count=%d logs=%s", strings.Count(out.String(), "level=WARN"), out.String())
	}
	s.noteSettled(run)
	if !s.skipSettledRun(run) {
		t.Fatal("successfully passed finished run was not settled")
	}
	if _, held := s.holds[run.RunID]; held || strings.Count(out.String(), "ended_as=run_ended") != 1 {
		t.Fatalf("settled finished run did not close its hold once: %s", out.String())
	}
}

func TestHoldCapacityEvictsOldestButKeepsUpdatedLiveStreak(t *testing.T) {
	s := &Service{cfg: Config{Logger: slog.New(slog.DiscardHandler)}, holds: map[seam.OpaqueID]holdState{}}
	old := time.Now().Add(-time.Hour)
	for i := 0; i < 4096; i++ {
		run := seam.OpaqueID(fmt.Sprintf("run-%04d", i))
		s.holds[run] = holdState{first: old.Add(time.Duration(i) * time.Millisecond), tries: 2}
	}
	live := seam.OpaqueID("run-2048")
	s.holds[live] = holdState{first: time.Now(), tries: 2, warned: true}
	s.hold("run-new", "running", "source_reconcile", errors.New("new failure"), time.Second)
	if got := s.holds[live]; got.tries != 2 || !got.warned {
		t.Fatalf("live outage streak was evicted: %+v", got)
	}
	if len(s.holds) != 4096 || s.holds["run-0000"].tries != 0 {
		t.Fatalf("capacity did not evict only the oldest hold: len=%d oldest=%+v", len(s.holds), s.holds["run-0000"])
	}
}

func TestEndedWarnedHoldClosesOnce(t *testing.T) {
	var out bytes.Buffer
	s := &Service{cfg: Config{Logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}, holds: map[seam.OpaqueID]holdState{
		"finished-run": {reason: "source_reconcile:failure", tries: 3, warned: true, first: time.Now().Add(-time.Minute)},
	}}
	s.endHold("finished-run", "run_ended")
	s.endHold("finished-run", "run_ended")
	if strings.Count(out.String(), "DAG reconciliation hold ended") != 1 || !strings.Contains(out.String(), "ended_as=run_ended") || !strings.Contains(out.String(), "level=INFO") {
		t.Fatalf("run-ended closure receipt missing or repeated: %s", out.String())
	}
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
