package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func liveControlDigest(req seam.LiveControlBegin) (string, error) {
	body, err := json.Marshal(struct {
		Principal seam.OpaqueID          `json:"principal_id"`
		Action    seam.LiveControlAction `json:"action"`
		Target    seam.LiveControlTarget `json:"target"`
		Waiter    *seam.JobWaiterTarget  `json:"waiter,omitempty"`
		Text      string                 `json:"text,omitempty"`
	}{req.Actor.PrincipalID, req.Action, comparableLiveControlTarget(req.Target), req.Waiter, req.Text})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func validateLiveControlRequest(req seam.LiveControlBegin) error {
	if !boundedIdentity(string(req.CommandID), 512) || !boundedIdentity(string(req.Actor.PrincipalID), 512) {
		return admissionProtocol("live_control_identity", "The live-control command identity is invalid.")
	}
	if req.Action != seam.LiveControlStop && req.Action != seam.LiveControlSteer && req.Action != seam.LiveControlDetach {
		return admissionProtocol("live_control_action", "The live-control action is not supported.")
	}
	if req.Action == seam.LiveControlSteer {
		if len(req.Text) == 0 || len(req.Text) > seam.LiveControlMaxTextBytes || !utf8.ValidString(req.Text) || strings.TrimSpace(req.Text) == "" {
			return admissionProtocol("live_control_text", "Steer text must be nonblank, valid UTF-8, and at most 64 KiB.")
		}
	} else if req.Text != "" {
		return admissionProtocol("live_control_text", "Stop and Detach do not accept text.")
	}
	if req.Action == seam.LiveControlDetach {
		if !waiterSelected(req.Target, req.Waiter) {
			return admissionProtocol("live_control_waiter", "Detach requires one exact active foreground waiter returned by query.")
		}
	} else if req.Waiter != nil {
		return admissionProtocol("live_control_waiter", "Only Detach may select a foreground waiter.")
	}
	if err := validateLiveControlActor(req.Actor); err != nil {
		return err
	}
	return validateLiveControlTarget(req.Target)
}

func validateLiveControlActor(actor seam.LiveControlActor) error {
	if actor.Endpoint != nil {
		if actor.Endpoint.EndpointID == "" || actor.Endpoint.Generation <= 0 || actor.Endpoint.PrincipalID != actor.PrincipalID {
			return admissionProtocol("live_control_actor", "The GUI endpoint does not belong to the actor principal.")
		}
		return nil
	}
	if actor.OperationID == "" || actor.ToolCallID == "" || actor.StandingAgentID == "" || actor.ConfigRevision.IsZero() || actor.Origin.Kind == "" {
		return admissionProtocol("live_control_provenance", "AI live control requires accepted operation, tool, standing-agent, config, and origin provenance.")
	}
	return nil
}

func validateLiveControlTarget(target seam.LiveControlTarget) error {
	for name, value := range map[string]string{
		"principal_id": string(target.PrincipalID), "operation_id": string(target.OperationID),
		"conversation_id": string(target.Conversation.ConversationID), "head_id": string(target.Conversation.HeadID),
		"message_id": string(target.MessageID), "usage_attempt_id": string(target.UsageAttemptID),
	} {
		if !boundedIdentity(value, 512) {
			return admissionProtocol("live_control_target", fmt.Sprintf("The live-control target %s is invalid.", name))
		}
	}
	if target.MessageGeneration < 0 || target.Conversation.Generation < 0 || target.ControlGeneration == 0 {
		return admissionProtocol("live_control_target", "The live-control target generation is invalid.")
	}
	if target.DAG != nil && (target.DAG.PrincipalID != target.PrincipalID || target.DAG.OperationID != target.OperationID) {
		return admissionProtocol("live_control_target", "The DAG target is not the accepted operation target.")
	}
	return nil
}

func sameLiveControlTarget(a, b seam.LiveControlTarget) bool {
	left, lerr := json.Marshal(comparableLiveControlTarget(a))
	right, rerr := json.Marshal(comparableLiveControlTarget(b))
	return lerr == nil && rerr == nil && string(left) == string(right)
}

func comparableLiveControlTarget(target seam.LiveControlTarget) seam.LiveControlTarget {
	target.ForegroundWaiters = nil
	return target
}

func waiterSelected(target seam.LiveControlTarget, selected *seam.JobWaiterTarget) bool {
	if selected == nil || selected.WaiterID == "" || selected.JobID == "" || selected.JobAttemptID == "" || selected.Revision < 1 {
		return false
	}
	for _, candidate := range target.ForegroundWaiters {
		if candidate == *selected {
			return true
		}
	}
	return false
}

func zeroLiveControlTarget(target seam.LiveControlTarget) bool {
	return reflect.DeepEqual(target, seam.LiveControlTarget{})
}

func liveControlStateRank(state string) int {
	switch state {
	case seam.LiveControlIntentRecorded:
		return 1
	case seam.LiveControlQueued:
		return 2
	case seam.LiveControlEffectReserved:
		return 3
	case seam.LiveControlIssued:
		return 4
	case seam.LiveControlDelivered, seam.LiveControlAcknowledged, seam.LiveControlRejected, seam.LiveControlDetached:
		return 5
	case seam.LiveControlTerminal, seam.LiveControlRefused, seam.LiveControlUncertain:
		return 6
	default:
		return 0
	}
}

func validateLiveControlFinish(action seam.LiveControlAction, current string, result seam.LiveControlResult) error {
	if result.FinishedAt.IsZero() {
		return errors.New("live control result requires finished_at")
	}
	if result.NoEffect && (result.RequestHandedOff || result.LocalCancellationRequested || current == seam.LiveControlIssued || current == seam.LiveControlRejected || current == seam.LiveControlAcknowledged || current == seam.LiveControlDelivered || current == seam.LiveControlTerminal || result.Issued || result.Acknowledged) {
		return admissionConflict("live_control_effect", "An issued live-control action cannot be finalized as no effect.")
	}
	if result.State == "" {
		if result.TerminalObserved {
			result.State = seam.LiveControlTerminal
		} else if result.Acknowledged {
			result.State = seam.LiveControlAcknowledged
		} else if result.Issued {
			result.State = seam.LiveControlIssued
		} else if result.NoEffect {
			result.State = seam.LiveControlRefused
		} else {
			return errors.New("live control result has no durable state")
		}
	}
	if liveControlStateRank(result.State) == 0 {
		return admissionConflict("live_control_state", "The live-control result state is invalid.")
	}
	switch result.State {
	case seam.LiveControlDelivered:
		if action != seam.LiveControlSteer {
			return admissionConflict("live_control_transition", "Only Steer may record ordinary request handoff.")
		}
		if !result.RequestHandedOff || result.SteerDelivery == nil || result.SteerDelivery.DeliveryUsageAttemptID == "" {
			return admissionConflict("live_control_evidence", "Delivered ordinary Steer requires a handed-off request and fresh usage attempt.")
		}
	case seam.LiveControlIssued:
		if !result.Issued && !result.LocalCancellationRequested {
			return admissionConflict("live_control_evidence", "Issued control requires an observed issue or local cancellation request.")
		}
	case seam.LiveControlAcknowledged:
		if !result.Acknowledged || !result.Issued {
			return admissionConflict("live_control_evidence", "Acknowledged control requires observed issue and acknowledgement.")
		}
	case seam.LiveControlTerminal:
		if !result.TerminalObserved {
			return admissionConflict("live_control_evidence", "Terminal control requires an observed terminal outcome.")
		}
	case seam.LiveControlRefused:
		if !result.NoEffect {
			return admissionConflict("live_control_evidence", "Refused control requires a no-effect observation.")
		}
	case seam.LiveControlRejected:
		if !result.Issued || result.Acknowledged {
			return admissionConflict("live_control_evidence", "Rejected control requires an issued request without acknowledgement.")
		}
	case seam.LiveControlDetached:
		if action != seam.LiveControlDetach || result.Detach == nil || result.Detach.Action.State != seam.JobActionDetached || result.Detach.Waiter.TransferCommandID == "" || result.Detach.Waiter.TransferReceiptID == "" {
			return admissionConflict("live_control_evidence", "Detached control requires the retained foreground transfer admission.")
		}
	}
	if result.State == seam.LiveControlDetached && action != seam.LiveControlDetach {
		return admissionConflict("live_control_transition", "Only Detach may settle as detached.")
	}
	if !liveControlTransitionAllowed(action, current, result.State) {
		return admissionConflict("live_control_transition", "The live-control transition is not allowed.")
	}
	return nil
}

func liveControlTransitionAllowed(action seam.LiveControlAction, current, next string) bool {
	if current == next {
		return true
	}
	switch current {
	case seam.LiveControlIntentRecorded:
		return next == seam.LiveControlQueued || next == seam.LiveControlEffectReserved || next == seam.LiveControlRefused
	case seam.LiveControlQueued:
		return next == seam.LiveControlEffectReserved || next == seam.LiveControlRefused
	case seam.LiveControlEffectReserved:
		return next == seam.LiveControlDelivered || next == seam.LiveControlIssued || next == seam.LiveControlRejected || next == seam.LiveControlAcknowledged || next == seam.LiveControlTerminal || next == seam.LiveControlUncertain || next == seam.LiveControlRefused || next == seam.LiveControlDetached && action == seam.LiveControlDetach
	case seam.LiveControlDelivered:
		return next == seam.LiveControlDelivered || next == seam.LiveControlTerminal || next == seam.LiveControlUncertain
	case seam.LiveControlIssued:
		return next == seam.LiveControlRejected || next == seam.LiveControlAcknowledged || next == seam.LiveControlTerminal || next == seam.LiveControlUncertain
	case seam.LiveControlRejected:
		return next == seam.LiveControlTerminal
	case seam.LiveControlAcknowledged:
		return next == seam.LiveControlTerminal || next == seam.LiveControlUncertain
	case seam.LiveControlUncertain:
		return next == seam.LiveControlTerminal || next == seam.LiveControlDetached && action == seam.LiveControlDetach || next == seam.LiveControlRefused && action == seam.LiveControlDetach
	default:
		return false
	}
}
