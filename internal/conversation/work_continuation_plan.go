package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workContinuation names the invocation that continues a work origin: the
// successor of a committed rollover, or the next turn of an open Jobs task. A
// zero sequence is an origin's first invocation; accepted is the invocation
// that already stands, when nothing continues it.
type workContinuation struct {
	sequence uint64
	previous seam.OpaqueID
	rollover seam.OpaqueID
	target   seam.ConversationCoordinate
	accepted *seam.WorkDispatchCommand
}

// planRolloverSuccessor finds what follows the origin's newest invocation.
func planRolloverSuccessor(ctx context.Context, r seam.WorkExecutionPlanRequest) (next workContinuation, err error) {
	inv, err := readLatestWorkInvocation(ctx, r.WorkOriginID)
	if isWorkInvocationMissing(err) {
		return next, nil
	}
	if err != nil {
		return next, err
	}
	if err = readOriginalWorkResult(ctx, &inv); err != nil {
		return next, err
	}
	next.accepted = &inv.Invocation.Command
	if inv.Invocation.Result == nil || inv.Invocation.Result.Outcome != seam.OutcomeCompleted {
		return next, nil
	}
	command, found, err := joinRolloverCommandBySource(ctx, seam.OpaqueID(inv.OperationID))
	if err != nil || !found {
		return next, err
	}
	rollover, err := readContextRollover(ctx, command)
	if err != nil {
		return next, err
	}
	if rollover.Phase != "committed" || rollover.Successor == nil {
		return next, nil
	}
	if workRolloverSettlementPending(rollover.CommandID) {
		return next, workRolloverSettlementRetry()
	}
	successor := *rollover.Successor
	if successor.ConversationID != r.Target.ConversationID || successor.StandingAgentID != r.Target.StandingAgentID {
		return next, admissionConflict("execution_rollover_target", "The requested target differs from the committed successor.")
	}
	// The successor conversation identity is fixed by the rollover;
	// resolve its current head here so intervening work rebases naturally.
	target, err := readCoordinate(ctx, successor.ConversationID)
	return workContinuation{sequence: inv.Invocation.Sequence + 1, previous: seam.OpaqueID(inv.OperationID), rollover: rollover.CommandID, target: target}, err
}

// planTaskTurn names the next turn of an open Jobs task. It follows the newest
// invocation; after a restart, which leaves none, it follows the saved result
// of the last turn.
func (s *Store) planTaskTurn(ctx context.Context, r seam.WorkExecutionPlanRequest, child seam.ConversationCoordinate) (next workContinuation, err error) {
	open, err := s.requireOpenTaskTurn(r.WorkOriginID)
	if err != nil {
		return next, err
	}
	next.sequence, next.previous = uint64(max(open.TaskTurn.Turn, 1))+1, open.Source.OperationID
	if inv, readErr := readLatestWorkInvocation(ctx, r.WorkOriginID); readErr == nil {
		next.sequence, next.previous = inv.Invocation.Sequence+1, seam.OpaqueID(inv.OperationID)
	} else if !isWorkInvocationMissing(readErr) {
		return next, readErr
	}
	next.target, err = openTurnTarget(ctx, r.WorkOriginID, child)
	return next, err
}

func (s *Store) requireOpenTaskTurn(origin seam.OpaqueID) (seam.ChildResultObservation, error) {
	st, err := s.children()
	if err != nil {
		return seam.ChildResultObservation{}, err
	}
	open, ok := st.openTaskTurn(origin)
	if !ok {
		return open, admissionConflict("task_turn_closed", "The Jobs task is not waiting for another turn.")
	}
	return open, nil
}

// noteTaskTurnStart keeps the child's job running while its next turn runs, so
// a restart that cuts the turn off reads as interrupted and one between turns
// does not. revert puts the ended state back when the turn was not admitted.
func (s *Store) noteTaskTurnStart(ctx context.Context, origin seam.OpaqueID) (revert func(), err error) {
	if err := s.settleChildJobContext(ctx, origin, jobfiles.StateRunning, ""); err != nil {
		return nil, err
	}
	return func() {
		if err := s.settleChildJobContext(context.WithoutCancel(ctx), origin, jobStateForOutcome(seam.OutcomeCompleted), ""); err != nil {
			slog.Warn("conversation.child.task_turn_start_unreverted", "module", "conversation", "child_origin_id", origin, "cause", err.Error(),
				"effect", "a restart before the next turn reads this task as interrupted")
		}
	}, nil
}
