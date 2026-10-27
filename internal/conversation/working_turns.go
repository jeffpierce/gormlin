package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxWorkingTurnsPerAppend = 64

// AppendWorkingTurns appends immutable, contiguous host-owned context. The
// accepted operation and usage/source coordinates are requalified in this same
// short transaction; no append can dispatch or cold-resume work.
func (s *Store) AppendWorkingTurns(ctx context.Context, append seam.WorkingTurnAppend) (uint64, error) {
	if err := validateLiveControlTarget(append.Target); err != nil {
		return 0, err
	}
	if len(append.Turns) == 0 || len(append.Turns) > maxWorkingTurnsPerAppend {
		return 0, admissionProtocol("working_turn_bounds", "The working-turn append is empty or exceeds its bound.")
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	actor := seam.LiveControlActor{PrincipalID: append.Target.PrincipalID}
	if err := s.qualifyLiveControlTargetTx(ctx, nil, actor, append.Target); err != nil {
		return 0, err
	}
	work.mu.Lock()
	saved := work.turns[append.Target.OperationID]
	work.mu.Unlock()
	current := int64(len(saved))
	exact := true
	for i, turn := range append.Turns {
		want := append.ExpectedRevision + uint64(i) + 1
		if turn.Sequence != want || turn.Sequence == 0 {
			return 0, admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
		}
		if err := validateWorkingTurnTx(ctx, nil, append.Target, turn); err != nil {
			return 0, err
		}
		content, links, _, marshalErr := workingTurnPayload(turn)
		if marshalErr != nil {
			return 0, marshalErr
		}
		if turn.Sequence > uint64(len(saved)) {
			exact = false
			continue
		}
		prior := saved[turn.Sequence-1].turn
		priorContent, priorLinks, _, priorErr := workingTurnPayload(prior)
		if priorErr != nil {
			return 0, priorErr
		}
		if prior.Role != turn.Role || string(priorContent) != string(content) || string(priorLinks) != string(links) ||
			prior.SourceUsageAttemptID != turn.SourceUsageAttemptID {
			return 0, admissionConflict("working_turn_reuse", "A working-turn sequence was reused with different content.")
		}
	}
	if exact {
		return uint64(current), nil
	}
	if append.ExpectedRevision != uint64(current) {
		return 0, admissionConflict("working_turn_revision", "The working-turn append lost its revision race.")
	}
	for _, turn := range append.Turns {
		if turn.Sequence <= uint64(current) {
			continue
		}
		if err := insertWorkingTurnTx(ctx, nil, append.Target.OperationID, turn); err != nil {
			return 0, err
		}
	}
	s.log.Debug("conversation.working_turns.appended", "module", "conversation", "operation_id", append.Target.OperationID,
		"turns", len(append.Turns), "revision", append.ExpectedRevision+uint64(len(append.Turns)))
	return append.ExpectedRevision + uint64(len(append.Turns)), nil
}

func validateWorkingTurnTx(ctx context.Context, _ *ledger.WriteTx, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	if turn.Role != seam.WorkingTurnUser && turn.Role != seam.WorkingTurnAssistant {
		return admissionProtocol("working_turn_role", "The working-turn role is invalid.")
	}
	if turn.SourceUsageAttemptID == "" {
		return admissionProtocol("working_turn_usage", "Every working turn requires its source usage attempt.")
	}
	if err := verifyWorkingUsage(ctx, nil, target, turn.SourceUsageAttemptID); err != nil {
		return err
	}
	if len(turn.ControlLinks) != 0 && turn.Role != seam.WorkingTurnUser {
		return admissionProtocol("working_turn_control_role", "A control receipt may only link a user working turn.")
	}
	if len(turn.ControlLinks) != 0 {
		if err := validateWorkingTurnControlText(ctx, nil, target, turn); err != nil {
			return err
		}
	}
	for _, link := range turn.ControlLinks {
		if err := verifyWorkingControl(ctx, nil, target, link); err != nil {
			return err
		}
	}
	return nil
}

func verifyWorkingUsage(ctx context.Context, _ *ledger.WriteTx, target seam.LiveControlTarget, attemptID seam.OpaqueID) error {
	attribution, _, err := readTargetUsage(ctx, nil, attemptID, target.OperationID)
	if err != nil {
		return err
	}
	if attribution.AttemptID != attemptID || attribution.OperationID != target.OperationID ||
		attribution.TraceID != target.TraceID || attribution.CommandID != target.AcceptedCommandID ||
		attribution.MessageID != target.MessageID || attribution.MessageGeneration != target.MessageGeneration ||
		attribution.ConversationID != target.Conversation.ConversationID ||
		attribution.HeadID != target.Conversation.HeadID || attribution.Generation != target.Conversation.Generation ||
		attribution.StandingAgentID != target.Conversation.StandingAgentID ||
		attribution.ConfigRevision.String() != target.ConfigRevision.String() ||
		attribution.SelectedBinding != target.Binding ||
		attribution.CredentialReferenceID != target.CredentialReferenceID ||
		attribution.CredentialGeneration != target.CredentialGeneration ||
		attribution.CredentialSource != target.CredentialSource {
		return admissionConflict("working_turn_usage_scope", "The working-turn usage attempt is outside the accepted operation scope.")
	}
	return nil
}

func verifyWorkingControl(ctx context.Context, _ *ledger.WriteTx, target seam.LiveControlTarget, link seam.WorkingTurnControlLink) error {
	command, err := loadLiveControlTx(ctx, nil, seam.LiveControlActor{PrincipalID: target.PrincipalID}, link.CommandID)
	if errors.Is(err, sql.ErrNoRows) {
		return admissionProtocol("working_turn_control_missing", "The working-turn control receipt is unavailable.")
	}
	if err != nil {
		return err
	}
	if command.Action != seam.LiveControlSteer || command.Target.OperationID != target.OperationID ||
		command.ReceiptID != link.ReceiptID || !sameLiveControlTarget(command.Target, target) ||
		command.State == seam.LiveControlIntentRecorded || command.State == seam.LiveControlQueued ||
		command.State == seam.LiveControlRefused || command.State == seam.LiveControlRejected {
		return admissionConflict("working_turn_control_scope", "The working-turn control receipt is not a delivered exact target.")
	}
	if link.QueueSequence == 0 || link.Boundary == "" || link.DeliveryUsageAttemptID == "" {
		return admissionProtocol("working_turn_control_link", "The working-turn control link is incomplete.")
	}
	queueSequence, boundary, deliveryAttempt, err := joinLiveControlQueue(ctx, link.CommandID)
	if err != nil {
		return err
	}
	if queueSequence != link.QueueSequence || boundary != link.Boundary || deliveryAttempt != link.DeliveryUsageAttemptID {
		return admissionConflict("working_turn_control_link", "The working-turn control link differs from its recorded receipt.")
	}
	return verifyFreshDeliveryUsage(ctx, nil, target, link.DeliveryUsageAttemptID)
}

func readWorkingTurnsTx(ctx context.Context, tx workingTurnQuerier, operationID string) (*seam.WorkingTurnSequence, error) {
	work.mu.Lock()
	saved := append([]storedWorkingTurn(nil), work.turns[seam.OpaqueID(operationID)]...)
	work.mu.Unlock()
	if len(saved) == 0 {
		return nil, nil
	}
	out := &seam.WorkingTurnSequence{}
	for index, item := range saved {
		turn := item.turn
		if turn.Sequence != uint64(index)+1 {
			return nil, fmt.Errorf("conversation: working-turn sequence %d is not contiguous; expected %d", turn.Sequence, index+1)
		}
		links := append([]seam.WorkingTurnControlLink(nil), turn.ControlLinks...)
		if err := hydrateInboxLinksTx(ctx, tx, links); err != nil {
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

func attachWorkingTurnsTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	operations, err := joinAssistantOperations(ctx, conversationID)
	if err != nil {
		return err
	}
	byGeneration := make(map[int64]*seam.WorkingTurnSequence)
	for generation, operationID := range operations {
		sequence, readErr := readWorkingTurnsTx(ctx, tx, string(operationID))
		if readErr != nil {
			return readErr
		}
		if sequence != nil {
			byGeneration[generation] = sequence
		}
	}
	for i := range messages {
		if messages[i].Role == "user" {
			messages[i].WorkingTurns = byGeneration[messages[i].Generation]
		}
	}
	return nil
}
