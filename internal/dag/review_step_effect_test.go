package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A review step that fails after its reservation was saved keeps that
// committed effect and says how far it got; a refusal before anything was
// saved stays routine. Synthetic stages and errors, through the real logger.
func TestReviewStepKeepsEffectAfterReservation(t *testing.T) {
	broken := errors.New("synthetic final save failure")
	refused := invalid("not_admissible", "The task is not admissible yet.")
	for _, tc := range []struct {
		name                   string
		stage                  admissionReached
		err                    error
		outcome, effect, level string
		reached                string
	}{
		{"refused before reservation", admissionNothing, refused, "refused", "none", "INFO", "nothing"},
		{"failed after reservation", admissionReserved, broken, "partial", "committed", "ERROR", "reserved"},
		{"failed with an ID assigned", admissionChildAssigned, broken, "partial", "committed", "ERROR", "child_assigned"},
		{"failed after owner retention", admissionChildRetained, broken, "partial", "committed", "ERROR", "child_retained"},
		{"failed after enrollment", admissionChildEnrolled, broken, "partial", "committed", "ERROR", "child_enrolled"},
	} {
		log, _, read := realDiagLogger(t, slog.LevelInfo)
		var reached admissionReached
		func() {
			err := tc.err
			ctx, u := startDAGUnit(context.Background(), log, unitReviewStep)
			defer u.End(&err)
			ctx, progress := withAdmissionProgress(ctx)
			noteAdmission(ctx, tc.stage)
			noteAdmission(ctx, admissionNothing) // never moves back
			reached = *progress
			u.Set("admission_reached", reached.String())
			settleStep(u, reached, err)
		}()
		lines := unitLines(read(), unitReviewStep)
		if len(lines) != 1 {
			t.Fatalf("%s: lines=%d", tc.name, len(lines))
		}
		l := lines[0]
		f, _ := l["fields"].(map[string]any)
		if reached != tc.stage || l["outcome"] != tc.outcome || l["effect_state"] != tc.effect || l["level"] != tc.level || f["admission_reached"] != tc.reached || l["cause"] == nil {
			t.Errorf("%s: %v", tc.name, l)
		}
		if testing.Verbose() {
			t.Logf("%s: level=%v outcome=%v effect=%v reached=%v", tc.name, l["level"], l["outcome"], l["effect_state"], f["admission_reached"])
		}
	}
}

// An assigned child ID is not enrollment: only a nil return from the child
// admission is.
func TestAssignedChildIsNotEnrollment(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin seam.OpaqueID
		err    error
		want   admissionReached
	}{
		{"ID assigned, admission failed", "origin", errors.New("activation failed"), admissionChildAssigned},
		{"no ID, admission failed", "", errors.New("prepare failed"), admissionReserved},
		{"admission returned nil", "origin", nil, admissionChildEnrolled},
	} {
		ctx, p := withAdmissionProgress(context.Background())
		noteAdmission(ctx, admissionReserved)
		noteAdmittedChild(ctx, tc.origin, tc.err)
		if *p != tc.want {
			t.Errorf("%s: reached %s want %s", tc.name, *p, tc.want)
		}
	}
	noteAdmittedChild(context.Background(), "origin", nil) // no tracker: no-op
}

// Owner retention is confirmed only by its own run write: a retention the
// run refused leaves the step at child_assigned. Real run writes.
func TestRetentionIsConfirmedByItsWrite(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", State: "pending", Attempts: []*attemptDoc{{ID: "attempt", State: "pending", Reason: "admission_incomplete"}}}
	if err = s.insert(&runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{task}}); err != nil {
		t.Fatal(err)
	}
	child := seam.ChildAdmission{WorkOriginID: "origin", ReceiptID: "receipt"}
	for _, tc := range []struct {
		attempt seam.OpaqueID
		want    admissionReached
		fails   bool
	}{
		{"attempt", admissionChildRetained, false},
		{"other-attempt", admissionChildAssigned, true}, // the reserved attempt is not current
	} {
		ctx, p := withAdmissionProgress(context.Background())
		noteAdmission(ctx, admissionReserved)
		err := s.retainNoted(ctx, "run", "task", tc.attempt, child)
		if (err != nil) != tc.fails || *p != tc.want {
			t.Errorf("%s: err=%v reached=%s want %s", tc.attempt, err, *p, tc.want)
		}
	}
}

// A step that fails after its reservation saved, with no yield, is the pass's
// cause even when later steps succeed; a later yield does not replace a
// swallowed failure. The pass's own tally, through the real logger.
func TestAdvancePassKeepsSwallowedFailures(t *testing.T) {
	busy := fmt.Errorf("later step: %w", jobfiles.ErrStoreBusy)
	stepErr := errors.New("synthetic final save failure")
	holdErr := errors.New("synthetic hold save failure")
	writeFailed := &runWriteDispositionError{RunID: "run", Cause: errors.New("synthetic disk full")}
	wrappedRefusal := &runWriteDispositionError{RunID: "run", Cause: invalid("not_admissible", "The task is not admissible yet.")}
	unconfirmed := &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("synthetic read back failure")}
	for _, tc := range []struct {
		name                   string
		run                    func(*advanceTally) error
		outcome, effect, level string
		detail                 string
		yield                  any
	}{
		{"failure after reservation, then an admit", func(t *advanceTally) error {
			t.step(admissionReserved, stepErr)
			t.step(admissionChildEnrolled, nil)
			t.finish(2)
			return nil
		}, "partial", "committed", "ERROR", "synthetic final save failure", nil},
		{"failure after reservation alone", func(t *advanceTally) error {
			t.step(admissionChildAssigned, stepErr)
			t.finish(1)
			return nil
		}, "partial", "committed", "ERROR", "synthetic final save failure", nil},
		{"routine refusal only", func(t *advanceTally) error {
			t.step(admissionNothing, invalid("not_admissible", "The task is not admissible yet."))
			t.finish(1)
			return nil
		}, "completed", "none", "INFO", "", nil},
		{"failed hold save, then a yield", func(t *advanceTally) error {
			t.step(admissionNothing, invalid(causeNoHigherMember, "No higher member."))
			t.hold(false, holdErr)
			if !t.step(admissionNothing, busy) {
				return errors.New("yield not reported")
			}
			return busy
		}, "failed", "none", "ERROR", "synthetic hold save failure", true},
		{"definite reservation write failure", func(t *advanceTally) error {
			t.step(admissionNothing, writeFailed)
			t.step(admissionNothing, wrappedRefusal)
			t.finish(2)
			return nil
		}, "failed", "none", "ERROR", "synthetic disk full", nil},
		{"unconfirmed reservation write", func(t *advanceTally) error {
			if !t.step(admissionNothing, unconfirmed) {
				return errors.New("unconfirmed write did not stop the pass")
			}
			return unconfirmed
		}, "unknown", "unknown", "ERROR", "", nil},
		{"failure, then an unconfirmed write", func(t *advanceTally) error {
			t.step(admissionReserved, stepErr)
			t.step(admissionNothing, unconfirmed)
			return unconfirmed
		}, "partial", "unknown", "ERROR", "synthetic final save failure", nil},
		{"unconfirmed hold save, then an admit", func(t *advanceTally) error {
			t.step(admissionNothing, invalid(causeNoHigherMember, "No higher member."))
			t.hold(false, unconfirmed)
			t.step(admissionChildEnrolled, nil)
			t.finish(2)
			return nil
		}, "unknown", "unknown", "ERROR", "", nil},
		{"yield after an admit", func(t *advanceTally) error {
			t.step(admissionChildEnrolled, nil)
			t.step(admissionNothing, busy)
			return busy
		}, "superseded", "committed", "INFO", "", nil},
	} {
		log, _, read := realDiagLogger(t, slog.LevelInfo)
		func() {
			_, u := startDAGUnit(context.Background(), log, unitReviewAdvance)
			tally := &advanceTally{unit: u}
			err := tc.run(tally)
			defer u.End(&err)
			tally.settle(err)
		}()
		lines := unitLines(read(), unitReviewAdvance)
		if len(lines) != 1 {
			t.Fatalf("%s: lines=%d", tc.name, len(lines))
		}
		l := lines[0]
		f, _ := l["fields"].(map[string]any)
		cause, _ := l["cause"].(map[string]any)
		if l["outcome"] != tc.outcome || l["effect_state"] != tc.effect || l["level"] != tc.level || f["later_yield"] != tc.yield {
			t.Errorf("%s: %v", tc.name, l)
		}
		if tc.detail != "" && cause["detail"] != tc.detail {
			t.Errorf("%s: cause %v", tc.name, cause)
		}
		if testing.Verbose() {
			t.Logf("%s: level=%v outcome=%v effect=%v later_yield=%v detail=%v counts=%v", tc.name, l["level"], l["outcome"], l["effect_state"], f["later_yield"], cause["detail"], l["counts"])
		}
	}
}
