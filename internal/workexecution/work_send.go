package workexecution

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const unitWorkSend = "work.send"

// workSend names one send: the planned path admits a fresh plan; the
// pending path re-admits the frozen command of an admission a restart left
// unsettled (executor_pending_admission.go). The stage names are the ones the
// enrollment hold reports when the send fails.
type workSend struct {
	path       string
	buildStage string
	sendStage  string
}

var (
	plannedWorkSend = workSend{path: "planned", buildStage: "build_work_dispatch", sendStage: "send_work"}
	pendingWorkSend = workSend{path: "pending_admission", buildStage: "build_pending_work_dispatch", sendStage: "reconcile_pending_work_dispatch"}
)

// sendWork builds the dispatch capability for command and hands it to the
// message authority. It ends in one work.send unit event after the
// authority answered, carrying the accepted operation and trace ids. That
// event replaces the "work send observed" and "pending work admission
// reconciled" Info lines.
//
// The unit's own operation_id is empty: the operation is minted by the
// message authority during SendWork, after the unit started, and the unit
// API takes it only at start. The accepted id is the accepted_operation_id
// field instead.
func (e *Executor) sendWork(ctx context.Context, producer *conversation.WorkProducer, origin seam.OpaqueID, command seam.WorkDispatchCommand, how workSend) (err error) {
	ctx, unit := diag.StartUnit(ctx, e.log, diag.UnitSpec{Kind: unitWorkSend})
	defer unit.End(&err)
	unit.Set("path", how.path)
	unit.Set("work_origin_id", safeID(origin))
	unit.Set("command_id", safeID(command.CommandID))
	unit.Set("conversation_id", safeID(command.Target.ConversationID))
	unit.Set("config_revision_expected", command.ExpectedConfigRevision)
	if command.PreviousOperationID != "" {
		unit.Set("previous_operation_id", safeID(command.PreviousOperationID))
	}
	stop := unit.Stage("build_dispatch")
	admission, err := e.store.NewWorkDispatch(producer, e.endpoint, command)
	stop()
	if err != nil {
		unit.Set("stage", how.buildStage)
		unit.SetEffect(seam.EffectNone) // nothing was handed to the message authority
		return at(how.buildStage, err)
	}
	stop = unit.Stage("send")
	result, err := e.messages.SendWork(ctx, admission, discardSink{})
	stop()
	if err != nil {
		unit.Set("stage", how.sendStage)
		unit.SetEffect(seam.EffectUnknown) // the authority may have admitted it before failing
		return at(how.sendStage, err)
	}
	accepted := result.Accepted
	unit.Set("accepted_operation_id", safeID(accepted.OperationID))
	unit.Set("accepted_trace_id", safeID(accepted.TraceID))
	unit.Set("accepted_state", string(accepted.State))
	unit.Set("message_id", safeID(accepted.MessageID))
	switch accepted.State {
	case seam.AcceptanceAccepted:
		unit.SetEffect(seam.EffectCommitted) // the authority returned the accepted admission
	case seam.AcceptanceRejected:
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetEffect(seam.EffectNone)
		if accepted.Error != nil {
			unit.SetCause(seam.CauseFromTypedError(*accepted.Error))
		}
	case seam.AcceptanceHeld:
		unit.SetOutcome(seam.UnitOutcomeHeld)
		unit.SetEffect(seam.EffectNone)
		unit.MarkOperatorActionable() // a named operator hold: the work waits until an operator clears it
		if accepted.Hold != nil {
			unit.Set("hold_id", accepted.Hold.HoldID)
		}
	default:
		unit.SetOutcome(seam.UnitOutcomeUnknown)
		unit.SetEffect(seam.EffectUnknown)
	}
	return nil
}
