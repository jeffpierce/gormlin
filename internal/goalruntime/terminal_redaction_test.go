package goalruntime

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalFailureCauseRedactsBeforeComparison(t *testing.T) {
	const secret = "synthetic-secret-value"
	input := &seam.TypedError{Message: "fallback password=" + secret, UnderlyingCause: seam.UnderlyingCause{Message: "connection failed: token=" + secret}}
	first := safeGoalFailureCause(input)
	if strings.Contains(first, secret) || !strings.Contains(first, "<redacted>") || first != safeGoalFailureCause(input) {
		t.Fatalf("underlying cause was not safely and consistently normalized: %q", first)
	}
	input.UnderlyingCause.Message = ""
	fallback := safeGoalFailureCause(input)
	if strings.Contains(fallback, secret) || !strings.Contains(fallback, "<redacted>") {
		t.Fatalf("fallback cause was not redacted: %q", fallback)
	}
}
