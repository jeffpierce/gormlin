package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// A review step that fails after its reservation was saved, or after a child
// was enrolled, keeps that committed effect; a refusal before anything was
// saved stays routine. Synthetic errors and stages, through the real logger.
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
		{"failed after child enrolled", admissionChildEnrolled, broken, "partial", "committed", "ERROR", "child_enrolled"},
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
	noteAdmittedChild(context.Background(), "origin") // no tracker: no-op
}

// A later yield does not replace an earlier fallback hold's save error.
func TestLaterYieldKeepsHoldSaveError(t *testing.T) {
	busy := fmt.Errorf("later step: %w", jobfiles.ErrStoreBusy)
	holdErr := errors.New("synthetic hold save failure")
	for _, tc := range []struct {
		name                   string
		holdErr                error
		outcome, effect, level string
		yield                  any
	}{
		{"yield after a failed hold save", holdErr, "partial", "committed", "ERROR", true},
		{"yield alone", nil, "superseded", "committed", "INFO", nil},
	} {
		log, _, read := realDiagLogger(t, slog.LevelInfo)
		func() {
			err := busy
			_, u := startDAGUnit(context.Background(), log, unitReviewAdvance)
			defer u.End(&err)
			settleAdvance(u, true, tc.holdErr, err)
		}()
		lines := unitLines(read(), unitReviewAdvance)
		if len(lines) != 1 {
			t.Fatalf("%s: lines=%d", tc.name, len(lines))
		}
		l := lines[0]
		f, _ := l["fields"].(map[string]any)
		cause, _ := l["cause"].(map[string]any)
		chain := fmt.Sprint(cause["chain"])
		if l["outcome"] != tc.outcome || l["effect_state"] != tc.effect || l["level"] != tc.level || f["later_yield"] != tc.yield {
			t.Errorf("%s: %v", tc.name, l)
		}
		if tc.holdErr != nil && cause["detail"] != "synthetic hold save failure" {
			t.Errorf("%s: cause is not the hold's: %v", tc.name, cause)
		}
		if testing.Verbose() {
			t.Logf("%s: level=%v outcome=%v effect=%v later_yield=%v chain=%v", tc.name, l["level"], l["outcome"], l["effect_state"], f["later_yield"], chain)
		}
	}
}
