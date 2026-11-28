package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A pass that committed something keeps that effect unless an unconfirmed
// write ends it (then unknown); the error is kept as the cause. Synthetic errors, through the real logger.
func TestSettlePassKeepsEarlierCommits(t *testing.T) {
	busy := fmt.Errorf("later step: %w", jobfiles.ErrStoreBusy)
	broken := errors.New("synthetic save failure")
	unconfirmed := &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("read back")}
	cancelled := fmt.Errorf("observe: %w", context.Canceled)
	for _, tc := range []struct {
		name      string
		committed bool
		err       error
		returned  bool // the pass returned err (else it recorded a swallowed one)
		outcome   string
		effect    string
		level     string
	}{
		{"later yield after commit", true, busy, true, "superseded", "committed", "INFO"},
		{"later failure after commit", true, broken, true, "partial", "committed", "ERROR"},
		{"unconfirmed write after commit", true, unconfirmed, true, "unknown", "unknown", "ERROR"}, // the uncertainty wins the canonical field
		{"cancel after commit", true, cancelled, true, "cancelled", "committed", "INFO"},
		{"yield, nothing committed", false, busy, true, "superseded", "none", "INFO"},
		{"swallowed hold save error", false, broken, false, "failed", "none", "ERROR"},
		{"swallowed hold save error after admit", true, broken, false, "partial", "committed", "ERROR"},
	} {
		log, _, read := realDiagLogger(t, slog.LevelInfo)
		func() {
			var ret error
			if tc.returned {
				ret = tc.err
			}
			_, u := startDAGUnit(context.Background(), log, unitReviewAdvance)
			defer u.End(&ret)
			settlePass(u, seam.PhaseReconciliation, tc.committed, tc.err)
		}()
		lines := unitLines(read(), unitReviewAdvance)
		if len(lines) != 1 {
			t.Fatalf("%s: lines=%d", tc.name, len(lines))
		}
		l := lines[0]
		if l["outcome"] != tc.outcome || l["effect_state"] != tc.effect || l["level"] != tc.level || l["cause"] == nil {
			t.Errorf("%s: outcome=%v effect=%v level=%v cause=%v", tc.name, l["outcome"], l["effect_state"], l["level"], l["cause"])
		}
	}
}

// Admission recovery's saves count toward the Reconcile pass: a pass whose
// only change was a recovery ends committed, not noop.
func TestReconcileCountsAdmissionRecovery(t *testing.T) {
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
	err := f.s.Reconcile(f.ctx, f.run.RunID)
	lines := unitLines(read(), unitReconcile)
	if len(lines) != 1 {
		t.Fatalf("pass lines=%d (err %v)", len(lines), err)
	}
	l := lines[0]
	counts, _ := l["counts"].(map[string]any)
	if counts["admissions_recovered"] != float64(1) || l["effect_state"] != "committed" {
		t.Fatalf("pass after a recovery (err %v): %v", err, l)
	}
	if testing.Verbose() {
		t.Logf("pass: outcome=%v effect=%v err=%v", l["outcome"], l["effect_state"], err)
	}
}

// Changes a failed run write held are counted as unconfirmed when the write
// may have landed, and as unsaved only when it is known not to have. Synthetic
// errors, through the real logger, as reconcile_commit.go counts them.
func TestUnsavedCountKeepsUncertainWritesApart(t *testing.T) {
	refused := &runWriteDispositionError{RunID: "run", Cause: errors.New("synthetic refused write")}
	unconfirmed := &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("read back")}
	for _, tc := range []struct {
		name, want, not, outcome, effect string
		err                              error
	}{
		{"refused write", "transitions_unsaved", "transitions_unconfirmed", "failed", "none", refused},
		{"unconfirmed write", "transitions_unconfirmed", "transitions_unsaved", "unknown", "unknown", unconfirmed},
	} {
		log, _, read := realDiagLogger(t, slog.LevelError)
		func() {
			err := tc.err
			ctx, u := startDAGUnit(context.Background(), log, unitReconcile)
			defer u.End(&err)
			// commitReconciledSaved counts against the pass on ctx.
			diag.UnitFrom(ctx).Count(unsavedCount("transitions", err), 2)
			settlePass(u, seam.PhaseReconciliation, false, err)
		}()
		lines := unitLines(read(), unitReconcile)
		if len(lines) != 1 {
			t.Fatalf("%s: lines=%d", tc.name, len(lines))
		}
		l := lines[0]
		counts, _ := l["counts"].(map[string]any)
		if counts[tc.want] != float64(2) || counts[tc.not] != nil || l["outcome"] != tc.outcome || l["effect_state"] != tc.effect {
			t.Errorf("%s: %v", tc.name, l)
		}
		if testing.Verbose() {
			t.Logf("%s: level=%v outcome=%v effect=%v counts=%v", tc.name, l["level"], l["outcome"], l["effect_state"], counts)
		}
	}
	if unsavedCount("holds", unconfirmed) != "holds_unconfirmed" || unsavedCount("holds", refused) != "holds_unsaved" {
		t.Fatal("hold counts do not follow the write's disposition")
	}
}
