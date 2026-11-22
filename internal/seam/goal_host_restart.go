package seam

import "context"

// GoalBoundaryInterruptedByHostShutdown is the decision outcome of a primary
// goal turn that the host's own shutdown (an orderly quit or restart) cut off.
// Nobody asked it to stop: the goal stays active, and the first boot after it
// continues the goal once (goals.Store.DueCheckIns, HostRestart candidates).
const GoalBoundaryInterruptedByHostShutdown = "interrupted_by_host_shutdown"

// GoalBoundaryReasonHostShutdown is the reason on that interrupted decision;
// GoalBoundaryReasonHostRestart is the reason on the continuation the next boot
// starts for it.
const (
	GoalBoundaryReasonHostShutdown = "host_shutdown"
	GoalBoundaryReasonHostRestart  = "host_restart"
)

// GoalHostRestartInput is what the agent is told on the continuation turn a
// boot starts for a goal whose last turn the previous process's shutdown cut off.
const GoalHostRestartInput = "Gormlin restarted while this goal was running; continue the goal from its current state."

type hostShutdownCancellationKey struct{}

// WithHostShutdownCancellation marks ctx as belonging to the terminal
// observation of an operation the host's shutdown cancelled, as opposed to one
// an operator stopped. The message authority knows which (its operation's
// shutdown-cancellation flag); the goal boundary classifies on it.
func WithHostShutdownCancellation(ctx context.Context) context.Context {
	return context.WithValue(ctx, hostShutdownCancellationKey{}, true)
}

// HostShutdownCancellation reports whether ctx carries that mark.
func HostShutdownCancellation(ctx context.Context) bool {
	v, _ := ctx.Value(hostShutdownCancellationKey{}).(bool)
	return v
}
