package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// finalize retires the operation from host-owned state: it leaves inFlight,
// becomes the last-observed operation, and its outcome is counted. This is
// the only place terminal bookkeeping happens, so Diagnostic never
// double-counts or reads a half-updated operation.
func (a *Authority) finalize(job *dispatchJob, outcome seam.Outcome, failure *seam.TypedError) {
	var errCode seam.Code
	if failure != nil {
		errCode = failure.Code
	}
	op := job.op
	now := time.Now().UTC()
	settleTurn(job, outcome, failure, job.partialCommitted, now)
	a.settleInboxDispatch(context.Background(), job, false, string(errCode))
	a.observeWokenChildEnd(job)
	a.mu.Lock()
	if _, found := a.inFlight[op.operationID]; found {
		delete(a.inFlight, op.operationID)
		a.poolOwnerRevision++
	}
	a.counts[outcome]++
	// Set only by the host's own shutdown cancellation; an operator Cancel clears it.
	hostShutdown := op.shutdownCancellation
	summary := &seam.OperationSummary{
		OperationID: op.operationID, TraceID: op.traceID, CommandID: op.commandID,
		Binding: &op.binding, Outcome: outcome, TerminalAt: &now, ErrorCode: errCode,
	}
	a.lastObserved = summary
	a.mu.Unlock()
	// The op has left the registry: tell the work count. The result frame's own pushes came before this delete.
	a.notifyWork(op.conversationID)
	retireOrdinaryInvocation(a, op.operationID, outcome)
	a.finishControlledContext(op, outcome)
	if goal := a.terminalGoalExecution(op); goal != nil && goal.WorkRole == "primary" && a.onGoalTerminal != nil {
		continuationRoute := providerKey(job.binding)
		if job.routeModel != nil {
			continuationRoute = providerKey(job.routeModel.BindingProjection())
		}
		paced := job.lastFailurePaced && job.lastPacedRoute == continuationRoute
		goalCtx := context.Background()
		if hostShutdown && outcome == seam.OutcomeCancelled {
			goalCtx = seam.WithHostShutdownCancellation(goalCtx)
		}
		if err := a.onGoalTerminal(goalCtx, *goal, job.cmd, job.binding, seam.WorkBindingIntent{}, seam.CloneRouteModelCoordinate(job.routeModel), outcome, failure, paced, job.receiptID); err != nil {
			a.logWith(op.operationID, op.traceID).Warn("message: goal terminal observation failed", "effect", "goal continuation is not advanced for this operation", "decision_point", "goal_continuation", "outcome", outcome, "cause_type", typedCauseType(err))
		}
	}

	endTurn(op.turn) // once, after the terminal bookkeeping and before anyone hears the operation ended
	if a.onTerminal != nil {
		a.onTerminal(op.operationID)
	}
	if job.retryHeldChild {
		time.AfterFunc(time.Second, func() { a.scheduleInbox(op.conversationID) })
	} else {
		a.scheduleInbox(op.conversationID)
	}
}
