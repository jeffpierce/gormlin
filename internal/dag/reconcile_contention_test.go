package dag

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildCaptureContentionIsSuperseded(t *testing.T) {
	err := fmt.Errorf("reconcile: %w", seam.TypedError{Code: seam.CodeRouteUnavailable, Retryability: seam.RetrySafeAfterBackoff,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_capture_in_progress"}})
	outcome, effect := unitEnd(err)
	if outcome != seam.UnitOutcomeSuperseded || effect != seam.EffectNone {
		t.Fatalf("contention unit end = %s/%s, want superseded/none", outcome, effect)
	}
}

func TestChildCaptureContentionUnitEndsAtInfo(t *testing.T) {
	err := fmt.Errorf("reconcile: %w", seam.TypedError{Code: seam.CodeRouteUnavailable, Retryability: seam.RetrySafeAfterBackoff,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_capture_in_progress"}})
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	_, unit := startDAGUnit(context.Background(), log, unitReconcile)
	settlePass(unit, seam.PhaseReconciliation, false, err)
	unit.End(nil)

	lines := unitLines(read(), unitReconcile)
	if len(lines) != 1 || lines[0]["level"] != "INFO" || lines[0]["outcome"] != string(seam.UnitOutcomeSuperseded) || lines[0]["effect_state"] != string(seam.EffectNone) {
		t.Fatalf("contention unit end should be routine INFO/superseded/none: %v", lines)
	}
}
