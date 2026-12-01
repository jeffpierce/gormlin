package dag

import (
	"fmt"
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
