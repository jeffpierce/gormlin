package goalruntime

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A cancel caused by the goal's own Pause must not report that the goal stays
// active (review of 6c238a0c8, run 5a9be1b3).
func TestCancellationClassificationFollowsDecision(t *testing.T) {
	_, _, effect := cancellationClassification(false, seam.GoalContinuationDecision{Outcome: seam.GoalBoundaryNotActive}, seam.GoalPaused)
	if strings.Contains(effect, "stays active") {
		t.Fatalf("paused goal reported as active: %q", effect)
	}
	if !strings.Contains(effect, "paused") || !strings.Contains(effect, "no continuation is scheduled") {
		t.Fatalf("paused goal effect does not name its state: %q", effect)
	}
	_, _, effect = cancellationClassification(false, seam.GoalContinuationDecision{Outcome: seam.GoalBoundaryAwaitOperator}, seam.GoalActive)
	if !strings.Contains(effect, "stays active") || !strings.Contains(effect, seam.GoalCheckInInterval.String()) {
		t.Fatalf("operator stop effect does not name the real check-in: %q", effect)
	}
	classification, _, effect := cancellationClassification(true, seam.GoalContinuationDecision{Outcome: seam.GoalBoundaryAwaitOperator}, seam.GoalActive)
	if classification != "host_shutdown" || !strings.Contains(effect, "next boot") {
		t.Fatalf("host shutdown misclassified: %q %q", classification, effect)
	}
}
