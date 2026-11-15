package seam

import (
	"context"
	"errors"
	"strings"
)

// ErrJobProcessMembershipUnknown cannot be repaired by polling the same owner.
var ErrJobProcessMembershipUnknown = errors.New("created process membership is unconfirmed")

// ErrJobProcessExternalOutcomeUnknown retains an effect outside the native group
// when a partial launch lacks an external completion/identity observation.
var ErrJobProcessExternalOutcomeUnknown = errors.New("external process launch outcome is unconfirmed")

// ErrJobProcessReaderCloseUnconfirmed means the native reader owner retained
// an unsuccessful or interrupted close result. Repeating Close on that same
// owner cannot establish that the reader was released.
var ErrJobProcessReaderCloseUnconfirmed = errors.New("owned process reader close remains unconfirmed")

// ErrJobProcessTerminateUnconfirmed means the request entered its effect
// boundary but the native call did not return its result.
var ErrJobProcessTerminateUnconfirmed = errors.New("owned process termination request remains unconfirmed")

func JobCleanupUnobservable(err error) bool {
	return errors.Is(err, ErrJobProcessMembershipUnknown) || errors.Is(err, ErrJobProcessExternalOutcomeUnknown) || errors.Is(err, ErrJobProcessReaderCloseUnconfirmed)
}

// JobProcessCleanupObserver adds newer cleanup facts from still-owned handles.
// It never changes Wait's immutable result or upgrades its output-drain facts.
// Unknown membership is not group completion, even when the root has exited.
type JobProcessCleanupObserver interface {
	ObserveCleanup(context.Context) (JobProcessExit, error)
}

// ObserveJobCleanup must be used with Close's result: terminal process evidence
// does not prove every owned resource was released successfully.
func ObserveJobCleanup(ctx context.Context, process JobProcess) (JobProcessExit, error) {
	if observer, ok := process.(JobProcessCleanupObserver); ok {
		return observer.ObserveCleanup(ctx)
	}
	return process.Wait(ctx)
}

// JobUsesContainer recognizes retained producer metadata from before the new
// uncertainty flag. Omission of that flag is not native-only evidence.
func JobUsesContainer(job JobRecord) bool {
	args := job.Command.Argv
	return strings.HasPrefix(job.Command.ResolvedRuntime, "container:") ||
		(len(args) >= 4 && args[0] == "run" && args[1] == "--rm" && args[2] == "--name" && strings.HasPrefix(args[3], "gormlin-"))
}

func JobExternalOutcomeUnresolved(job JobRecord) bool {
	if job.ExternalOutcomeUnconfirmed {
		return true
	}
	if !JobUsesContainer(job) {
		return false
	}
	// These are existing durable pre-creation/no-process facts, not an inference
	// from root disappearance, omitted fields, or a native exit code.
	return job.State != JobAccepted && job.ReasonCode != "launch_cleanup_pending_no_process"
}

// JobNativeGroupRecovery identifies an actual native adapter eligible for its
// existing qualified group-recovery fallback. Decorators with external effects
// must not forward this capability. An absent observer alone grants no authority.
type JobNativeGroupRecovery interface {
	NativeProcessGroupRecoveryIdentity() HostProcessIdentity
}
