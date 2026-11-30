package dag

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The controller's order: RecoverAdmissions on its own, then Reconcile. The
// recovery's save is on its own event (the Reconcile after it finds nothing
// left and is noop), and a failed recovery still has an event with its cause
// though no Reconcile follows. Real run writes and logger.
func TestStandaloneRecoveryHasItsOwnEvent(t *testing.T) {
	f := newGoalHoldFixture(t, "a")
	if err := f.s.mutate(f.run.RunID, func(r *runDoc) error {
		task := r.task("a")
		command := seam.ChildCreateCommand{CommandID: "admission-command"}
		task.Attempts = append(task.Attempts, &attemptDoc{ID: "attempt-2", Ordinal: 1, State: "pending", Reason: "admission_incomplete", AdmissionPending: &command, CancelRequested: true})
		task.Current, task.State, task.Reason = "attempt-2", "pending", "admission_incomplete"
		r.State, r.StopRequested = "running", true
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	f.s.log = log
	if err := f.s.RecoverAdmissions(f.ctx, f.run.RunID); err != nil {
		t.Fatal(err)
	}
	_ = f.s.Reconcile(f.ctx, f.run.RunID)
	missingErr := f.s.RecoverAdmissions(f.ctx, "missing-run")
	all := read()
	recovers := unitLines(all, unitAdmissionRecover)
	passes := unitLines(all, unitReconcile)
	if len(recovers) != 2 || len(passes) != 1 || missingErr == nil {
		t.Fatalf("recover lines=%d pass lines=%d missing err=%v", len(recovers), len(passes), missingErr)
	}
	saved, failed, pass := recovers[0], recovers[1], passes[0]
	counts, _ := saved["counts"].(map[string]any)
	if saved["outcome"] != "completed" || saved["effect_state"] != "committed" || counts["admissions_recovered"] != float64(1) {
		t.Errorf("saved recovery: %v", saved)
	}
	if pass["outcome"] != "noop" || pass["effect_state"] != "none" {
		t.Errorf("reconcile after recovery: %v", pass)
	}
	if failed["cause"] == nil || failed["outcome"] == "completed" || failed["outcome"] == "noop" {
		t.Errorf("failed recovery: %v", failed)
	}
	if testing.Verbose() {
		for _, l := range []map[string]any{saved, pass, failed} {
			t.Logf("%v: level=%v outcome=%v effect=%v counts=%v cause=%v", l["unit_kind"], l["level"], l["outcome"], l["effect_state"], l["counts"], l["cause"])
		}
	}
}
