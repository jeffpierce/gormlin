package message

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishAcceptedSend takes ownership of a confirmed admission's original job
// and provider lease, including after an in-process work reconciliation.
func (a *Authority) finishAcceptedSend(ctx context.Context, job *dispatchJob, accepted seam.Accepted, pooled *poolPick, log *slog.Logger, pending *pendingWorkAttempt) (seam.Accepted, error) {
	op, cmd, binding := job.op, job.cmd, job.binding
	a.captureGoalExecution(ctx, job, log)
	markAcceptStage(ctx, "goal_capture")
	job.policyAccepted = &accepted
	cmd = job.cmd
	logAcceptedModelSettings(log, op)
	a.announcePool(ctx, job, pooled, log)
	markAcceptStage(ctx, "route_notice")
	if a.journal != nil {
		a.mu.Lock()
		op.journalAdmitted = true
		a.mu.Unlock()
		// From here readActiveWork counts the operation (queued).
		a.notifyWork(op.conversationID)
	}
	if job.nativeRefresh != nil {
		log.Info("message: native tool refresh bound", "receipt", true, "refresh_command_id", job.nativeRefresh.CommandID, "refresh_receipt_id", job.nativeRefresh.ReceiptID, "source_session_id", job.nativeRefresh.SourceSessionID, "source_head", job.nativeRefresh.HeadID, "tool_catalog_digest", job.nativeRefresh.Snapshot.Tools.Digest, "tool_count", job.nativeRefresh.Snapshot.Tools.Count, "provider_effect", false)
	}
	a.logPalaceInstructions(job)
	a.mu.Lock()
	if pending != nil {
		if op.pendingWork != pending {
			a.mu.Unlock()
			return seam.Accepted{}, &seam.WorkAdmissionUnsettledError{OperationID: op.operationID, Cause: ownerChanged("retained work owner changed")}
		}
		op.pendingWork = nil
	}
	if a.journal != nil {
		job.sink = newJournalSink(job.sink, a.journal, cmd, op)
	}
	// The input this turn's admission claimed is settled when the provider takes
	// the request, whoever started the turn: the inbox, or a Jobs task's next turn.
	op.inboxStartItems = append([]seam.OpaqueID(nil), cmd.InboxItems...)
	depth := a.queuedCount
	job.queuedAt = time.Now()
	a.cmdQueue = append(a.cmdQueue, job)
	a.queuedCount++
	select {
	case a.cmdWake <- struct{}{}:
	default:
	}
	a.mu.Unlock()
	defer close(job.ready)

	a.mu.Lock()
	a.lastObserved = &seam.OperationSummary{OperationID: op.operationID, TraceID: op.traceID, CommandID: cmd.CommandID,
		Binding: &binding, StartedAt: job.acceptedAt}
	a.mu.Unlock()
	noteAcceptedTurn(job, depth+1)
	noteSendDecision(op.turn, accepted, "admitted_to_dispatch_queue")
	markAcceptStage(ctx, "queued")
	if err := job.sink.Accepted(accepted); err != nil {
		return accepted, fmt.Errorf("message: emit accepted: %w", err)
	}
	return accepted, nil
}
