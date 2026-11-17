package message

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishAcceptedSend takes ownership of a confirmed admission's original job
// and provider lease, including after an in-process reconciliation.
func (a *Authority) finishAcceptedSend(ctx context.Context, job *dispatchJob, accepted seam.Accepted, pooled *poolPick, log *slog.Logger, pending *pendingWorkAttempt, gui *pendingGUIAttempt) (seam.Accepted, error) {
	op, cmd, binding := job.op, job.cmd, job.binding
	a.captureGoalExecution(ctx, job, log)
	job.policyAccepted = &accepted
	cmd = job.cmd
	logAcceptedModelSettings(log, op)
	a.announcePool(ctx, job, pooled, log)
	if a.journal != nil {
		a.mu.Lock()
		op.journalAdmitted = true
		a.mu.Unlock()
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
		a.releaseWorkAdmissionSlotLocked(op)
	}
	if gui != nil {
		if op.pendingGUI != gui {
			a.mu.Unlock()
			return seam.Accepted{}, &seam.InboxStartAdmissionUnsettledError{OperationID: op.operationID, Cause: ownerChanged("retained inbox owner changed")}
		}
		op.pendingGUI = nil
	}
	if a.journal != nil {
		job.sink = newJournalSink(job.sink, a.journal, cmd, op)
	}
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
	log.Info("message: accepted", "model_binding_id", binding.ModelBindingID,
		"account_id", binding.AccountID, "route_instance_id", binding.RouteInstanceID,
		"vendor_model_id", binding.VendorModelID, "route_model_observation_id", routeModelObservationID(job.routeModel),
		"decision_point", "route_selection", "queue_depth", depth+1, "bound", 0,
		"config_revision", op.configRevision, "workspace_root", op.workspaceRoot,
		"workspace_source", op.workspaceSource, "workspace_revision", op.workspaceRevision)
	logSendAcceptance(log, cmd, accepted, "admitted_to_dispatch_queue")
	if err := job.sink.Accepted(accepted); err != nil {
		return accepted, fmt.Errorf("message: emit accepted: %w", err)
	}
	return accepted, nil
}
