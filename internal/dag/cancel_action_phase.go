package dag

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *CancelAction) BindProducer(p *conversation.WorkProducer, id seam.WorkProducerIdentity, owner *CancelActionProducerOwner) error {
	if len(id.PrincipalID) > maxCancelActionIDBytes || len(id.StandingAgentID) > maxCancelActionIDBytes || len(id.ConversationID) > maxCancelActionIDBytes || len(id.ResourceID) > maxCancelActionIDBytes {
		return cancelActionCapacity()
	}
	if p == nil || owner == nil || owner.closed.Load() || id.Kind != producerKind || !cancelActionID(string(id.ResourceID)) || (id.PrincipalID != "" && !cancelActionID(string(id.PrincipalID))) || !cancelActionID(string(id.StandingAgentID)) || !cancelActionID(string(id.ConversationID)) {
		return invalid("cancel_action_producer", "The original cancellation producer is unavailable.")
	}
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if owner.closed.Load() || id.ResourceID != r.work.RunID || r.phase != CancelActionReady {
		return conflict("cancel_action_producer", "The cancellation producer differs.")
	}
	if r.producerBound {
		if r.producer != p || r.identity != id || r.producerOwner != owner {
			return conflict("cancel_action_producer", "The original producer cannot be replaced.")
		}
		return nil
	}
	r.producer = p
	r.producerBound = true
	r.producerOwner = owner
	r.identity = seam.WorkProducerIdentity{Kind: strings.Clone(id.Kind), ResourceID: cloneCancelID(id.ResourceID), PrincipalID: cloneCancelID(id.PrincipalID), StandingAgentID: cloneCancelID(id.StandingAgentID), ConversationID: cloneCancelID(id.ConversationID)}
	return nil
}

func (a *CancelAction) BeginStop() error { return a.begin(CancelActionReady, CancelActionStopEntered) }
func (a *CancelAction) BeginMessageCancel() error {
	return a.begin(CancelActionStopReturned, CancelActionMessageEntered)
}
func (a *CancelAction) BeginCapture() error {
	return a.begin(CancelActionStopReturned, CancelActionCaptureEntered)
}
func (a *CancelAction) BeginRecord() error {
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if (r.phase != CancelActionMessageReturned && r.phase != CancelActionCaptureReturned) || r.response == "" || !r.producerBound || r.producerOwner == nil || r.producerOwner.closed.Load() {
		return cancelActionBusy()
	}
	r.phase = CancelActionRecordEntered
	return nil
}
func (a *CancelAction) begin(from, to CancelActionPhase) error {
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if r.phase != from || r.producer == nil || r.producerOwner == nil || r.producerOwner.closed.Load() {
		return cancelActionBusy()
	}
	if to == CancelActionMessageEntered && r.stopDisposition != "cancel_requested" && r.stopDisposition != "already_finished" {
		return conflict("cancel_action_phase", "The Stop result does not name a message cancellation.")
	}
	if to == CancelActionCaptureEntered && r.stopDisposition != "stopped" {
		return conflict("cancel_action_phase", "The Stop result does not name an unadmitted child.")
	}
	r.phase = to
	return nil
}

func (a *CancelAction) FinishStop(reply seam.WorkerRosterStopReply, effectErr error) error {
	if effectErr != nil {
		return effectErr
	}
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if r.phase != CancelActionStopEntered {
		return cancelActionBusy()
	}
	switch reply.Disposition {
	case "stopped":
		x := reply.Stop
		if x == nil || x.Command.ChildWorkOriginID != r.work.WorkOriginID || x.Command.ProducerRevision <= 0 || x.Producer != r.identity || !cancelActionID(string(x.StopID)) || !cancelActionID(string(x.Command.CommandID)) || !cancelActionID(string(x.OperationID)) || !cancelActionID(string(x.ReceiptID)) || !validCancelCoordinate(x.Child) || !validCancelCoordinate(x.Parent) {
			return conflict("cancel_action_stop", "The original Stop receipt differs from this cancellation.")
		}
		r.stopOriginalCommand = cloneCancelID(x.Command.CommandID)
		r.stopID = cloneCancelID(x.StopID)
		r.originalStop = seam.ChildStopCommand{CommandID: r.stopOriginalCommand, ChildWorkOriginID: r.work.WorkOriginID, ProducerRevision: x.Command.ProducerRevision}
		r.child, r.parent = cloneCancelCoordinate(x.Child), cloneCancelCoordinate(x.Parent)
		r.operation = cloneCancelID(x.OperationID)
		r.source = seam.ChildResultSource{Kind: "unadmitted_stop", OperationID: r.operation, ReceiptID: cloneCancelID(x.ReceiptID)}
		r.capture.Source = r.source
	case "cancel_requested", "already_finished":
		x := reply.Invocation
		if x == nil || x.WorkOriginID != r.work.WorkOriginID || x.Command.WorkOriginID != r.work.WorkOriginID || !cancelActionID(string(x.Accepted.OperationID)) {
			return conflict("cancel_action_stop", "The stopped invocation differs from this cancellation.")
		}
		if reply.WorkStop != nil && (reply.WorkStop.WorkOriginID != r.work.WorkOriginID || reply.WorkStop.Producer != r.identity || reply.WorkStop.LatestOperationID != x.Accepted.OperationID || !cancelActionID(string(reply.WorkStop.StopID)) || !cancelActionID(string(reply.WorkStop.CommandID)) || !validCancelCoordinate(reply.WorkStop.Child) || !validCancelCoordinate(reply.WorkStop.Parent)) {
			return conflict("cancel_action_stop", "The retained Stop producer differs.")
		}
		r.operation = cloneCancelID(x.Accepted.OperationID)
		if reply.WorkStop != nil {
			r.stopID = cloneCancelID(reply.WorkStop.StopID)
			r.workStopCommand = cloneCancelID(reply.WorkStop.CommandID)
			r.workStopSequence = reply.WorkStop.InvocationSequence
			r.child, r.parent = cloneCancelCoordinate(reply.WorkStop.Child), cloneCancelCoordinate(reply.WorkStop.Parent)
		}
	default:
		return conflict("cancel_action_stop", "The Stop result is unavailable.")
	}
	r.stopDisposition = reply.Disposition
	r.phase = CancelActionStopReturned
	return nil
}

func (a *CancelAction) FinishMessageCancel(outcome seam.CancelOutcome, effectErr error) error {
	if effectErr != nil {
		return effectErr
	}
	switch outcome {
	case seam.CancelledBeforeStart, seam.CompletedBeforeCancel, seam.CancelEffectUnobserved, seam.CancelNotFound:
	default:
		return invalid("cancel_response", "Cancellation response is not a qualified request outcome.")
	}
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if r.phase != CancelActionMessageEntered {
		return cancelActionBusy()
	}
	r.response = string(outcome)
	r.phase = CancelActionMessageReturned
	return nil
}

func (a *CancelAction) FinishCapture(obs seam.ChildResultObservation, effectErr error) error {
	if effectErr != nil {
		return effectErr
	}
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if r.phase != CancelActionCaptureEntered {
		return cancelActionBusy()
	}
	if obs.ChildWorkOriginID != r.work.WorkOriginID || obs.Producer != r.identity || obs.Source != r.source || obs.Child != r.child || obs.Parent != r.parent || !cancelActionID(string(obs.ResultID)) || !cancelActionID(string(obs.ReceiptID)) {
		return conflict("cancel_action_capture", "The captured result differs from the original Stop.")
	}
	r.resultID, r.receiptID = cloneCancelID(obs.ResultID), cloneCancelID(obs.ReceiptID)
	r.response = "stopped_before_admission"
	r.phase = CancelActionCaptureReturned
	return nil
}

func (a *CancelAction) FinishRecord(effectErr error) error {
	if effectErr != nil {
		return effectErr
	}
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if r.phase != CancelActionRecordEntered {
		return cancelActionBusy()
	}
	r.phase = CancelActionRecordReturned
	r.producer = nil
	return nil
}
