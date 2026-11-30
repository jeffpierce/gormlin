package workexecution

import (
	"context"
	"errors"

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
	return e.sendAdmission(ctx, unit, admission, how)
}

// sendAdmission hands a built admission to the message authority and settles
// the unit from its answer.
func (e *Executor) sendAdmission(ctx context.Context, unit *diag.Unit, admission seam.WorkDispatchAdmission, how workSend) error {
	stop := unit.Stage("send")
	result, err := e.messages.SendWork(ctx, admission, discardSink{})
	stop()
	if err != nil {
		unit.Set("stage", how.sendStage)
		settleSendFailure(unit, result.Accepted, err)
		return at(how.sendStage, err)
	}
	settleSendAnswer(unit, result)
	return nil
}

// stoppedBeforeAdmission reports the conversation store's refusal for a child
// whose stop was recorded before provider admission
// (conversation/child_stop.go childStopRefusal). Prepare returns it bare and
// SendWork passes it through unchanged (message/work_send.go), before any
// dispatch: nothing was sent.
func stoppedBeforeAdmission(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeCancelled &&
		typed.UnderlyingCause.Source == "internal/conversation" && typed.UnderlyingCause.Type == "child_stopped_before_admission"
}

// recordAccepted writes what the authority returned: the envelope it
// accepted or rejected, the message it minted and the hold it named.
func recordAccepted(unit *diag.Unit, accepted seam.Accepted) {
	unit.Set("accepted_operation_id", safeID(accepted.OperationID))
	unit.Set("accepted_trace_id", safeID(accepted.TraceID))
	unit.Set("accepted_state", string(accepted.State))
	unit.Set("message_id", safeID(accepted.MessageID))
	if accepted.Hold != nil {
		unit.Set("hold_id", accepted.Hold.HoldID)
	}
}

// settleSendFailure records a SendWork that returned an error. SendWork
// returns its envelope beside the error (message/work_send.go), so when the
// authority got as far as accepting or rejecting the send, its ids, its state
// and its rejection stay on the event beside the error that ended the call:
// a rejection whose recording failed is still a rejection with known ids.
// The error stays the unit's cause, and the effect stays unknown, because the
// authority may have saved part of its answer before it failed.
//
// The exceptions are a child whose stop was recorded before admission (the
// conversation store's refusal, see stoppedBeforeAdmission): cancelled with
// no effect; and a refusal the usage owner qualified as made before any
// possible effect (seam.UsageEffectRefusal): its effect is none, and a
// qualified cancellation (a child stopped before admission) is cancelled,
// the same reading message/dispatch_support.go gives it.
func settleSendFailure(unit *diag.Unit, accepted seam.Accepted, err error) {
	var noEffect seam.UsageEffectRefusal
	var typed seam.TypedError
	switch {
	case stoppedBeforeAdmission(err):
		unit.SetOutcome(seam.UnitOutcomeCancelled)
		unit.SetEffect(seam.EffectNone)
		unit.Set("stopped_before_admission", true)
	case errors.As(err, &noEffect) && noEffect.NoEffectQualified():
		unit.SetEffect(seam.EffectNone)
		unit.Set("no_effect_qualified", true)
		if errors.As(err, &typed) && typed.Code == seam.CodeCancelled {
			unit.SetOutcome(seam.UnitOutcomeCancelled)
		}
	default:
		unit.SetEffect(seam.EffectUnknown)
	}
	if accepted.OperationID == "" && accepted.State == "" {
		return // the authority returned no envelope
	}
	recordAccepted(unit, accepted)
	if accepted.Error != nil {
		unit.Set("rejection_code", string(accepted.Error.Code))
		unit.Set("rejection_phase", string(accepted.Error.Phase))
		unit.Set("rejection_retryability", string(accepted.Error.Retryability))
	}
}

// settleSendAnswer records a SendWork that returned without error. A replay
// (result.Replayed: the conversation store answered with a decision it had
// already saved) wrote nothing in this send, so its effect is observed, not
// committed, and only a refusal this send saved says its decision was
// recorded. A decision an earlier call left pending and this send saved
// (result.SavedPendingDecision) is this send's write: committed.
func settleSendAnswer(unit *diag.Unit, result seam.WorkSendResult) {
	accepted := result.Accepted
	recordAccepted(unit, accepted)
	if result.Replayed {
		unit.Set("replayed", true)
	}
	if result.SavedPendingDecision {
		unit.Set("saved_pending_decision", true) // this send saved a decision an earlier call left pending
	}
	saved := seam.EffectCommitted
	if result.Replayed {
		saved = seam.EffectObserved
	}
	switch accepted.State {
	case seam.AcceptanceAccepted:
		unit.SetEffect(saved) // the authority returned the accepted admission
	case seam.AcceptanceRejected:
		// A fresh work refusal is saved as the command's admission decision before it is returned
		// (message/send_refusal.go recordWorkRefusal, conversation/work_decision_record.go), and that
		// decision governs any later replay of the command: the refusal is committed, not effect-free.
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetEffect(saved)
		if !result.Replayed {
			unit.Set("decision_recorded", true)
		}
		if accepted.Error != nil {
			unit.SetCause(seam.CauseFromTypedError(*accepted.Error))
		}
	case seam.AcceptanceHeld:
		unit.SetOutcome(seam.UnitOutcomeHeld)
		unit.SetEffect(seam.EffectNone)
		unit.MarkOperatorActionable() // a named operator hold: the work waits until an operator clears it
	default:
		unit.SetOutcome(seam.UnitOutcomeUnknown)
		unit.SetEffect(seam.EffectUnknown)
	}
}
