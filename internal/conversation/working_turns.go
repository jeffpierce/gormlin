package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxWorkingTurnsPerAppend = 64

// AppendWorkingTurns appends immutable, contiguous host-owned context. The
// accepted operation and usage/source coordinates are requalified before it is appended; no append can dispatch or cold-resume work.
func (s *Store) AppendWorkingTurns(ctx context.Context, request seam.WorkingTurnAppend) (uint64, error) {
	if err := validateLiveControlTarget(request.Target); err != nil {
		return 0, err
	}
	if len(request.Turns) == 0 || len(request.Turns) > maxWorkingTurnsPerAppend {
		return 0, admissionProtocol("working_turn_bounds", "The working-turn append is empty or exceeds its bound.")
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if _, err := s.qualifyLiveControlTarget(ctx, request.Target); err != nil {
		return 0, err
	}
	work.mu.Lock()
	saved := appendWorkingSnapshot(work.turns[request.Target.OperationID])
	work.mu.Unlock()
	current := int64(len(saved))
	for i, row := range saved {
		if row.turn.Sequence != uint64(i)+1 {
			return 0, admissionConflict("working_turn_sequence", "Retained working context is not contiguous.")
		}
	}
	if request.ExpectedRevision > uint64(current) {
		return 0, admissionConflict("working_turn_revision", "The working-turn revision is ahead of retained context.")
	}
	exact := true
	for i, turn := range request.Turns {
		want := request.ExpectedRevision + uint64(i) + 1
		if turn.Sequence != want || turn.Sequence == 0 {
			return 0, admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
		}
		_, _, identity, marshalErr := workingTurnPayload(turn)
		if marshalErr != nil {
			return 0, marshalErr
		}
		if turn.Sequence > uint64(len(saved)) {
			if hasWorkingInboxLink(turn) {
				return 0, admissionProtocol("working_turn_inbox_owner", "Inbox delivery links are recorded by the host inbox owner.")
			}
			if err := validateWorkingTurn(ctx, request.Target, turn); err != nil {
				return 0, err
			}
			exact = false
		} else {
			_, _, retained, err := workingTurnPayload(saved[turn.Sequence-1].turn)
			if err != nil {
				return 0, err
			}
			if retained != identity {
				return 0, admissionConflict("working_turn_payload", "The occupied working-turn sequence contains different context.")
			}
			if err := validateRetainedWorkingTurn(ctx, request.Target, turn); err != nil {
				return 0, err
			}
		}
	}
	if exact {
		work.mu.Lock()
		unchanged := sameStoredWorking(work.turns[request.Target.OperationID], saved)
		work.mu.Unlock()
		if !unchanged {
			return 0, admissionConflict("working_turn_revision", "Retained context changed during replay qualification.")
		}
		return uint64(current), nil
	}
	var pending []storedWorkingTurn
	for _, turn := range request.Turns {
		if turn.Sequence <= uint64(current) {
			continue
		}
		copy, err := cloneWorkingTurn(turn)
		if err != nil {
			return 0, err
		}
		cutoff := int64(-1)
		if turn.Role == seam.WorkingTurnAssistant {
			cutoff = operationStreamHead(request.Target.OperationID)
		}
		pending = append(pending, storedWorkingTurn{turn: copy, frameCutoff: cutoff})
	}
	work.mu.Lock()
	if !sameStoredWorking(work.turns[request.Target.OperationID], saved) {
		work.mu.Unlock()
		return 0, admissionConflict("working_turn_revision", "Retained context changed while preparing the append.")
	}
	work.turns[request.Target.OperationID] = append(saved, pending...)
	work.mu.Unlock()
	s.log.Debug("conversation.working_turns.appended", "module", "conversation", "operation_id", request.Target.OperationID,
		"turns", len(request.Turns), "revision", request.ExpectedRevision+uint64(len(request.Turns)))
	return request.ExpectedRevision + uint64(len(request.Turns)), nil
}

func hasWorkingInboxLink(turn seam.WorkingTurn) bool {
	for _, link := range turn.ControlLinks {
		if link.InboxItemID != "" {
			return true
		}
	}
	return false
}

// A matching inbox link was already installed by its host owner. Requalify
// source usage and any independent legacy control receipts, without trying to
// turn the inbox item identity into a generic live-control command.
func validateRetainedWorkingTurn(ctx context.Context, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	if !hasWorkingInboxLink(turn) {
		return validateWorkingTurn(ctx, target, turn)
	}
	if turn.Role != seam.WorkingTurnUser {
		return admissionProtocol("working_turn_control_role", "A control receipt may only link a user working turn.")
	}
	retained := turn
	retained.ControlLinks = nil
	for _, link := range turn.ControlLinks {
		if link.InboxItemID == "" {
			retained.ControlLinks = append(retained.ControlLinks, link)
		}
	}
	return validateWorkingTurn(ctx, target, retained)
}

func validateWorkingTurn(ctx context.Context, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	if turn.Role != seam.WorkingTurnUser && turn.Role != seam.WorkingTurnAssistant {
		return admissionProtocol("working_turn_role", "The working-turn role is invalid.")
	}
	if turn.SourceUsageAttemptID == "" {
		return admissionProtocol("working_turn_usage", "Every working turn requires its source usage attempt.")
	}
	if err := verifyWorkingUsage(ctx, target, turn.SourceUsageAttemptID); err != nil {
		return err
	}
	if len(turn.ControlLinks) != 0 && turn.Role != seam.WorkingTurnUser {
		return admissionProtocol("working_turn_control_role", "A control receipt may only link a user working turn.")
	}
	if len(turn.ControlLinks) != 0 {
		if err := validateWorkingTurnControlText(ctx, target, turn); err != nil {
			return err
		}
	}
	for _, link := range turn.ControlLinks {
		if err := verifyWorkingControl(ctx, target, link); err != nil {
			return err
		}
	}
	return nil
}

func verifyWorkingUsage(ctx context.Context, target seam.LiveControlTarget, attemptID seam.OpaqueID) error {
	attribution, _, err := readTargetUsage(ctx, attemptID, target.OperationID)
	if err != nil {
		return err
	}
	if attribution.AttemptID != attemptID || attribution.OperationID != target.OperationID {
		return admissionConflict("working_turn_usage", "The working-turn usage attempt is unavailable for this operation.")
	}
	if attribution.TraceID != target.TraceID || attribution.CommandID != target.AcceptedCommandID ||
		attribution.MessageID != target.MessageID || attribution.MessageGeneration != target.MessageGeneration ||
		attribution.ConversationID != target.Conversation.ConversationID || attribution.HeadID != target.Conversation.HeadID ||
		attribution.Generation != target.Conversation.Generation || attribution.StandingAgentID != target.Conversation.StandingAgentID ||
		attribution.ConfigRevision.String() != target.ConfigRevision.String() || attribution.SelectedBinding != target.Binding ||
		attribution.CredentialReferenceID != target.CredentialReferenceID || attribution.CredentialGeneration != target.CredentialGeneration ||
		attribution.CredentialSource != target.CredentialSource {
		slog.Info("conversation.working_turn.scope_mismatch", "receipt", true, "module", "conversation",
			"operation_id", target.OperationID, "usage_attempt_id", attemptID, "cause_type", "usage_record_scope_changed")
	}
	return nil
}

func verifyWorkingControl(ctx context.Context, target seam.LiveControlTarget, link seam.WorkingTurnControlLink) error {
	command, err := loadLiveControl(seam.LiveControlActor{PrincipalID: target.PrincipalID}, link.CommandID)
	if errors.Is(err, errNotFound) {
		return admissionProtocol("working_turn_control_missing", "The working-turn control receipt is unavailable.")
	}
	if err != nil {
		return err
	}
	if command.Action != seam.LiveControlSteer || command.Target.OperationID != target.OperationID ||
		command.State == seam.LiveControlIntentRecorded || command.State == seam.LiveControlQueued ||
		command.State == seam.LiveControlRefused || command.State == seam.LiveControlRejected {
		return admissionConflict("working_turn_control_scope", "The working-turn control receipt is not a delivered exact operation.")
	}
	if !sameLiveControlTarget(command.Target, target) {
		slog.Info("conversation.working_turn.scope_mismatch", "receipt", true, "module", "conversation",
			"operation_id", target.OperationID, "control_command_id", link.CommandID, "cause_type", "control_target_scope_changed")
	}
	if link.QueueSequence == 0 || link.Boundary == "" || link.DeliveryUsageAttemptID == "" {
		return admissionProtocol("working_turn_control_link", "The working-turn control link is incomplete.")
	}
	return verifyFreshDeliveryUsage(ctx, target, link.DeliveryUsageAttemptID)
}

func readWorkingTurns(ctx context.Context, operationID string) (*seam.WorkingTurnSequence, error) {
	work.mu.Lock()
	saved := append([]storedWorkingTurn(nil), work.turns[seam.OpaqueID(operationID)]...)
	work.mu.Unlock()
	if len(saved) == 0 {
		return nil, nil
	}
	out := &seam.WorkingTurnSequence{}
	for index, item := range saved {
		turn, err := cloneWorkingTurn(item.turn)
		if err != nil {
			return nil, err
		}
		if turn.Sequence != uint64(index)+1 {
			return nil, fmt.Errorf("conversation: working-turn sequence %d is not contiguous; expected %d", turn.Sequence, index+1)
		}
		links := append([]seam.WorkingTurnControlLink(nil), turn.ControlLinks...)
		if err := hydrateInboxLinks(ctx, links); err != nil {
			return nil, err
		}
		turn.ControlLinks = links
		out.Turns = append(out.Turns, turn)
	}
	dispatch, found, err := joinDispatch(ctx, seam.OpaqueID(operationID))
	if err != nil {
		return nil, fmt.Errorf("conversation: reconstruct accepted working-turn input: %w", err)
	}
	if !found {
		return nil, admissionProtocol("working_turn_input", "The accepted working-turn input is unavailable.")
	}
	out.Turns = append([]seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: dispatch.Command.Input}}, out.Turns...)
	out.Revision = uint64(len(saved))
	return out, nil
}
