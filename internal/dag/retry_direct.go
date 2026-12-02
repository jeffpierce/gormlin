package dag

import (
	"context"
	"time"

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
	// directHeldReplaced: the attempt ended held (the goal, a ceiling or a policy kept its
	// request from being sent) and nothing runs for it; the retry replaces it.
	directHeldReplaced = "held_replaced"
)

// retryRuler says who asks for a retry and whether that caller may do it: the
// person in Board or Jobs on any run, or an agent that may rule on the run (the
// agent that started it, or any agent above it in the spawn chain up to Prime;
// see mayRule). Any other agent, and a worker's recovery call, may not.
func (s *Store) retryRuler(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand) (ruler, bool, error) {
	by := commandRuler(cmd)
	if autoRetryFrom(ctx) {
		// The host's own retry of a waiting task (transient_retry.go): it never reopens a stopped run.
		return ruler{Actor: rulerHostRetry, Reason: by.Reason}, !run.StopRequested, nil
	}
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
	allowed, via, err := s.mayRule(ctx, run.Parent, accepted)
	if err != nil || !allowed {
		return by, false, err
	}
	by.ConversationID, by.StandingAgentID = accepted.ConversationID, accepted.StandingAgentID
	s.log.Info("DAG retry authority", "module", "dag", "run_id", run.RunID, "task_id", cmd.TaskID, "via", via, "conversation_id", accepted.ConversationID, "standing_agent_id", accepted.StandingAgentID)
	return by, true, nil
}

// directRetryKind names what a retry accepts about the attempt it replaces, for
// the run log and the new attempt's record, or "" for a plain retry of a failed
// or cancelled attempt. It reads the saved run only.
func directRetryKind(t *taskDoc, a *attemptDoc, stalled bool) string {
	switch {
	case stalled:
		return directDispatchStalled
	case a != nil && a.State == string(seam.OutcomeInterrupted):
		return directInterrupted
	case a != nil && t != nil && t.State == "held" && a.State == string(seam.OutcomeHeld):
		return directHeldReplaced
	case t != nil && t.State == "cancelled" && (t.Reason == reasonStoppedAfterInterruption || t.Reason == reasonStoppedWhileHeld || t.Reason == reasonCancelledWhileHeld):
		return directStopSettled
	}
	return ""
}

// qualifyPlainRetry is the retry's one real gate: no second live paid attempt of
// a task. It refuses, in plain words, while the task's current attempt is still
// running or its admission is unsettled, and while its child is still active.
// Nothing else is proven: no source-backed outcome is read from the saved
// conversation, and no descendant or rebase check applies.
func (s *Store) qualifyPlainRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, origin seam.OpaqueID, g *retryGrant) error {
	if !g.allowed {
		return held("retry_not_parent", notYoursText)
	}
	t := run.task(cmd.TaskID)
	if !autoRetryFrom(ctx) && attemptBoundReached(t) { // the host's own retries are bounded by their wait budget, not by this limit
		return s.refuseAtAttemptBound(run.RunID, t, cmd.Action)
	}
	a := run.currentAttempt(t)
	if a == nil {
		return nil
	}
	if a.AdmissionPending != nil {
		return held("admission_incomplete", "This task's child is still being admitted. Retry it after that settles, or cancel the task first.")
	}
	stalled := false
	switch {
	case a.State == "completed":
		return held("retry_completed", "This task's attempt already completed; there is nothing to retry.")
	case heldWithoutWork(run, a):
		// A held attempt has no work in flight, so replacing it cannot run the task twice. Only a
		// child that is somehow still running keeps the retry refused.
		live, err := s.originLive(ctx, origin)
		if err != nil {
			return err
		}
		if live {
			return held("retry_attempt_live", "This task's held attempt still has a running child. Cancel it first, or retry it after it ends.")
		}
		s.log.Info("DAG retry replaces a held attempt", "module", "dag", "receipt", true, "run_id", run.RunID, "task_id", cmd.TaskID, "attempt_id", a.ID,
			"command_id", cmd.CommandID, "held_reason", a.Reason, "effect", "nothing was running for the held attempt; a new attempt is admitted")
	case !terminalAttempt(a.State):
		if !s.attemptStalled(run, t, a) {
			return held("retry_attempt_live", "This task's attempt is still running or held. Cancel it first, or retry it after it ends.")
		}
		active, err := s.invocationActive(ctx, origin)
		if err != nil {
			return err
		}
		if active {
			return held("retry_attempt_live", "This task's attempt has started running. Cancel it first, or retry it after it ends.")
		}
		stalled = true
	default:
		live, err := s.originLive(ctx, origin)
		if err != nil {
			return err
		}
		if live {
			return held("retry_attempt_live", "This task's attempt is still running. Cancel it first, or retry it after it ends.")
		}
	}
	g.direct = directRetryKind(t, a, stalled)
	return nil
}

// attemptStalled reports whether the attempt was admitted but its child never
// ran: the case dispatch_stalled used to hold. A retry replaces it and cancels
// the stalled child (stopStalledPredecessor).
func (s *Store) attemptStalled(run *runDoc, t *taskDoc, a *attemptDoc) bool {
	if a.Reason == reasonDispatchStalled {
		return true
	}
	if t == nil || t.Current != a.ID || a.WorkOriginID == "" || a.AdmissionAborted || a.CancelRequested || run.StopRequested || len(a.Results) > 0 || activeHold(run, a.ID) {
		return false
	}
	at := admittedAt(a)
	return !at.IsZero() && time.Since(at) >= dispatchStallAfter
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
	if kind == directHeldReplaced {
		return "started again in place of held attempt " + string(source) + "; nothing was running for it"
	}
	return "started again after the Stop settled attempt " + string(source)
}
