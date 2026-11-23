package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// interruptIfHostShutdown turns a child result that Gormlin's own shutdown
// cancelled (the message result carries the host_shutdown cause) into an
// interrupted observation. Nobody asked the child to stop, so it must stay
// retryable like a child a restart caught unfinished (child_restart.go), and a
// DAG task built on it becomes interrupted, never cancelled. A child an
// operator or agent stopped keeps its cancelled outcome. Reports whether it
// changed the observation.
func interruptIfHostShutdown(out *seam.ChildResultObservation) bool {
	if out.Outcome != seam.OutcomeCancelled || out.Error == nil || out.Error.UnderlyingCause.Type != seam.HostShutdownCauseType {
		return false
	}
	out.Outcome = seam.OutcomeInterrupted
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "Gormlin shut down while this child was running and cut it off; nobody stopped it. Anything it did before the shutdown stays done; start it again as a new task if the work is still wanted.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.child_host_shutdown", Type: seam.HostShutdownCauseType}}
	return true
}
