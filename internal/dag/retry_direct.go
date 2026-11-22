package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Retries that start a task again without a separate release step. The
// person's click, or the parent agent's call, is the acknowledgement that the
// earlier attempt's outcome is unknown; it is recorded on the new attempt.
const (
	// directInterrupted: the attempt's turn ended without a result. Gormlin
	// closed under it (boot marks its child job interrupted) or its provider
	// connection ended mid-turn; the child job is interrupted either way.
	directInterrupted = "interrupted"
	// directStopSettled: a Stop, or a cancel of a task held with nothing
	// running, settled the task while no attempt of it was live.
	directStopSettled = "stop_settled"
)

// retryRuler says who asks for a retry and whether that caller may reopen a
// stopped run or start an interrupted task again: the person in Board or Jobs
// on any run, or the run's parent agent (the standing agent that submitted
// it, in that conversation or its context-rollover successor) on its own run.
// Any other agent, and a worker's recovery call, may not.
func (s *Store) retryRuler(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand) (ruler, bool, error) {
	by := commandRuler(cmd)
	if cmd.Recovery != nil {
		return by, false, nil
	}
	if !cmd.FromAgent {
		return by, true, nil
	}
	if cmd.Actor == nil {
		return by, false, nil
	}
	accepted, err := s.readAcceptedCaller(ctx, *cmd.Actor)
	if err != nil {
		return by, false, err
	}
	parent, err := s.parentLineageHas(ctx, run.Parent, accepted)
	if err != nil || !parent {
		return by, false, err
	}
	by.ConversationID, by.StandingAgentID = accepted.ConversationID, accepted.StandingAgentID
	return by, true, nil
}

// directRetryKind names a retry that needs no source proof beyond the task's
// own record, or "" when the usual source-backed rule applies.
func directRetryKind(t *taskDoc, observation seam.ChildResultObservation) string {
	switch {
	case t != nil && t.State == "held" && t.Reason == reasonDispatchStalled && observation.ResultID == "":
		return directDispatchStalled
	case observation.Outcome == seam.OutcomeInterrupted && observation.Source.Kind != "native_local_abandon" && observation.Source.Kind != "ordinary_local_abandon":
		return directInterrupted
	case t != nil && t.State == "cancelled" && (t.Reason == reasonStoppedAfterInterruption || t.Reason == reasonStoppedWhileHeld || t.Reason == reasonCancelledWhileHeld):
		return directStopSettled
	}
	return ""
}

// qualifyDirectRetry accepts a direct retry from the person or the parent
// agent when nothing of the attempt's child is still running in this process.
func (s *Store) qualifyDirectRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, origin seam.OpaqueID, g retryGrant) error {
	if !g.allowed {
		return held("retry_not_parent", "Only the agent that started this run, from its own conversation, or the person in Board or Jobs can start this task again.")
	}
	if g.direct == directDispatchStalled {
		return s.qualifyStalledRetry(ctx, run, cmd, origin, g)
	}
	live, err := s.originLive(ctx, origin)
	if err != nil {
		return err
	}
	if live {
		return held("retry_attempt_live", "This task's attempt is still running. Retry it after that attempt ends.")
	}
	if descendantAttempts(run, cmd.TaskID) {
		return held("retry_descendant", "A descendant attempt already accepted this predecessor")
	}
	return nil
}

// originLive reports whether the attempt's child may still be running here:
// an invocation of its work origin is active in this process, or its child job
// is still running. An interrupted attempt has neither: its child job is
// interrupted (written when its turn ended without a result, or by boot for a
// job that was running when Gormlin closed), and after a restart this process
// holds no invocation of it at all.
func (s *Store) originLive(ctx context.Context, origin seam.OpaqueID) (bool, error) {
	if origin == "" {
		return false, nil
	}
	active, err := s.invocationActive(ctx, origin)
	if err != nil || active {
		return active, err
	}
	jobs, err := s.jobs()
	if err != nil {
		return false, err
	}
	job, err := jobs.Read(string(origin))
	if jobfiles.IsMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return job.State == jobfiles.StateRunning, nil
}

// invocationActive reports whether a turn of the origin is active in this process.
func (s *Store) invocationActive(ctx context.Context, origin seam.OpaqueID) (bool, error) {
	if origin == "" {
		return false, nil
	}
	present, err := s.conversations.WorkInvocationPresence(origin)
	if err != nil || !present {
		return false, err
	}
	latest, err := s.conversations.ReadLatestQualifiedWorkInvocation(ctx, origin)
	if err != nil {
		return false, err
	}
	return latest.Invocation.Active, nil
}

// directRetryNote is the run log's and the new attempt's record of what the
// retry accepted.
func directRetryNote(kind string, source seam.OpaqueID) string {
	if kind == directInterrupted {
		return "started again after interrupted attempt " + string(source) + "; its outcome is unknown and the retry accepts that"
	}
	if kind == directDispatchStalled {
		return "started again after attempt " + string(source) + " was admitted but its child never ran (dispatch_stalled); the abandoned child is cancelled"
	}
	return "started again after the Stop settled attempt " + string(source)
}
