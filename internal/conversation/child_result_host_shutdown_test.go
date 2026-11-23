package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A child the host's own shutdown cancelled is interrupted (retryable); one an
// operator stopped, and any other cancelled result, stays cancelled.
func TestInterruptIfHostShutdown(t *testing.T) {
	cancelled := func(cause string) seam.ChildResultObservation {
		return seam.ChildResultObservation{Outcome: seam.OutcomeCancelled,
			Error: &seam.TypedError{Code: seam.CodeCancelled, UnderlyingCause: seam.UnderlyingCause{Type: cause}}}
	}
	for cause, want := range map[string]seam.Outcome{
		seam.HostShutdownCauseType: seam.OutcomeInterrupted,
		"operation_cancelled":      seam.OutcomeCancelled,
		"execution_cancelled":      seam.OutcomeCancelled,
	} {
		out := cancelled(cause)
		interruptIfHostShutdown(&out)
		if out.Outcome != want {
			t.Errorf("cause %q: outcome %s, want %s", cause, out.Outcome, want)
		}
		if want == seam.OutcomeInterrupted && (out.Error == nil || out.Error.Code != seam.CodeUnsafeRetry) {
			t.Errorf("interrupted result lost its typed error: %+v", out.Error)
		}
		if got := jobStateForOutcome(out.Outcome); (want == seam.OutcomeInterrupted) != (got == "interrupted") {
			t.Errorf("cause %q: child job state %s", cause, got)
		}
	}
	completed := seam.ChildResultObservation{Outcome: seam.OutcomeCompleted}
	if interruptIfHostShutdown(&completed) {
		t.Error("a completed result was changed")
	}
}
