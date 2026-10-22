package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	actor := seam.LiveControlActor{PrincipalID: append.Target.PrincipalID}
	if err = s.qualifyLiveControlTargetTx(ctx, tx, actor, append.Target); err != nil {
		return 0, err
	}
	var current int64
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence),0) FROM live_control_working_turns WHERE operation_id=?", string(append.Target.OperationID)).Scan(&current); err != nil {
		return 0, err
	}
	if current < 0 {
		return 0, admissionProtocol("working_turn_revision", "The working-turn revision is invalid.")
	}
	exact := true
	for i, turn := range append.Turns {
		want := append.ExpectedRevision + uint64(i) + 1
		if turn.Sequence != want || turn.Sequence == 0 {
			return 0, admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
		}
		if err = validateWorkingTurnTx(ctx, tx, append.Target, turn); err != nil {
			return 0, err
		}
		content, links, digest, marshalErr := workingTurnPayload(turn)
		if marshalErr != nil {
			return 0, marshalErr
		}
		var role, savedContent, savedLinks, savedSource, savedDigest string
		rowErr := tx.QueryRow(ctx, "SELECT role,content_json,control_links_json,source_usage_attempt_id,digest FROM live_control_working_turns WHERE operation_id=? AND sequence=?",
			string(append.Target.OperationID), turn.Sequence).Scan(&role, &savedContent, &savedLinks, &savedSource, &savedDigest)
		if errors.Is(rowErr, sql.ErrNoRows) {
			exact = false
			continue
		}
		if rowErr != nil {
			return 0, rowErr
		}
		if role != string(turn.Role) || savedContent != string(content) || savedLinks != string(links) ||
			savedSource != string(turn.SourceUsageAttemptID) || savedDigest != digest {
			return 0, admissionConflict("working_turn_reuse", "A working-turn sequence was reused with different content.")
		}
	}
	if exact {
		if err = tx.Commit(); err != nil {
			return 0, err
		}
		return uint64(current), nil
	}
	if append.ExpectedRevision != uint64(current) {
		return 0, admissionConflict("working_turn_revision", "The working-turn append lost its revision race.")
	}
	for _, turn := range append.Turns {
		var exists int
		if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM live_control_working_turns WHERE operation_id=? AND sequence=?",
			string(append.Target.OperationID), turn.Sequence).Scan(&exists); err != nil {
			return 0, err
		}
		if exists != 0 {
			continue
		}
		if err = insertWorkingTurnTx(ctx, tx, append.Target.OperationID, turn); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return append.ExpectedRevision + uint64(len(append.Turns)), nil
}

func validateWorkingTurnTx(ctx context.Context, tx *ledger.WriteTx, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	if turn.Role != seam.WorkingTurnUser && turn.Role != seam.WorkingTurnAssistant {
		return admissionProtocol("working_turn_role", "The working-turn role is invalid.")
	}
	if turn.SourceUsageAttemptID == "" {
		return admissionProtocol("working_turn_usage", "Every working turn requires its source usage attempt.")
	}
	if err := verifyWorkingUsage(ctx, tx, target, turn.SourceUsageAttemptID); err != nil {
		return err
	}
	if len(turn.ControlLinks) != 0 && turn.Role != seam.WorkingTurnUser {
		return admissionProtocol("working_turn_control_role", "A control receipt may only link a user working turn.")
	}
	if len(turn.ControlLinks) != 0 {
		if err := validateWorkingTurnControlText(ctx, tx, target, turn); err != nil {
			return err
		}
	}
	for _, link := range turn.ControlLinks {
		if err := verifyWorkingControl(ctx, tx, target, link); err != nil {
			return err
		}
	}
	return nil
}

func verifyWorkingUsage(ctx context.Context, tx *ledger.WriteTx, target seam.LiveControlTarget, attemptID seam.OpaqueID) error {
	attribution, _, err := readTargetUsage(ctx, tx, attemptID, target.OperationID)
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

func verifyWorkingControl(ctx context.Context, tx *ledger.WriteTx, target seam.LiveControlTarget, link seam.WorkingTurnControlLink) error {
	command, err := loadLiveControlTx(ctx, tx, seam.LiveControlActor{PrincipalID: target.PrincipalID}, link.CommandID)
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
	var queueSequence int64
	var boundary, deliveryAttempt string
	err = tx.QueryRow(ctx, "SELECT queue_sequence,queue_boundary,delivery_usage_attempt_id FROM live_control_commands WHERE command_id=?",
		string(link.CommandID)).Scan(&queueSequence, &boundary, &deliveryAttempt)
	if err != nil {
		return err
	}
	if queueSequence != int64(link.QueueSequence) || boundary != link.Boundary || deliveryAttempt != string(link.DeliveryUsageAttemptID) {
		return admissionConflict("working_turn_control_link", "The working-turn control link differs from its durable receipt.")
	}
	return verifyFreshDeliveryUsage(ctx, tx, target, link.DeliveryUsageAttemptID)
}

func readWorkingTurnsTx(ctx context.Context, tx workingTurnQuerier, operationID string) (*seam.WorkingTurnSequence, error) {
	rows, err := tx.Query(ctx, "SELECT sequence,role,content_json,source_usage_attempt_id,control_links_json "+
		"FROM live_control_working_turns WHERE operation_id=? ORDER BY sequence ASC", operationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out *seam.WorkingTurnSequence
	var expected uint64 = 1
	for rows.Next() {
		var sequence uint64
		var role string
		var contentRaw, source, linksRaw string
		if err = rows.Scan(&sequence, &role, &contentRaw, &source, &linksRaw); err != nil {
			return nil, err
		}
		if sequence != expected {
			return nil, fmt.Errorf("conversation: working-turn sequence %d is not contiguous; expected %d", sequence, expected)
		}
		var content seam.Content
		var links []seam.WorkingTurnControlLink
		if json.Unmarshal([]byte(contentRaw), &content) != nil || json.Unmarshal([]byte(linksRaw), &links) != nil {
			return nil, admissionProtocol("working_turn_corrupt", "The durable working-turn content is invalid.")
		}
		if role != string(seam.WorkingTurnUser) && role != string(seam.WorkingTurnAssistant) {
			return nil, admissionProtocol("working_turn_corrupt", "The durable working-turn role is invalid.")
		}
		if err := hydrateInboxLinksTx(ctx, tx, links); err != nil {
			return nil, err
		}
		if out == nil {
			out = &seam.WorkingTurnSequence{}
		}
		out.Turns = append(out.Turns, seam.WorkingTurn{Sequence: sequence, Role: seam.WorkingTurnRole(role), Content: content, SourceUsageAttemptID: seam.OpaqueID(source), ControlLinks: links})
		expected++
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if out != nil {
		var commandRaw string
		if err = tx.QueryRow(ctx, "SELECT command_json FROM dispatch_intents WHERE operation_id=?", operationID).Scan(&commandRaw); err != nil {
			return nil, fmt.Errorf("conversation: reconstruct accepted working-turn input: %w", err)
		}
		var command seam.SendCommand
		if err = json.Unmarshal([]byte(commandRaw), &command); err != nil {
			return nil, admissionProtocol("working_turn_input", "The accepted working-turn input is invalid.")
		}
		out.Turns = append([]seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: command.Input}}, out.Turns...)
		out.Revision = expected - 1
	}
	return out, nil
}

func attachWorkingTurnsTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	rows, err := tx.Query(ctx, "SELECT o.operation_id,m.generation "+
		"FROM operations o JOIN messages m ON m.message_id=o.message_id "+
		"WHERE o.conversation_id=? AND m.role='assistant'", conversationID)
	if err != nil {
		return err
	}
	defer rows.Close()
	byGeneration := make(map[int64]*seam.WorkingTurnSequence)
	for rows.Next() {
		var operationID string
		var generation int64
		if err = rows.Scan(&operationID, &generation); err != nil {
			return err
		}
		sequence, readErr := readWorkingTurnsTx(ctx, tx, operationID)
		if readErr != nil {
			return readErr
		}
		if sequence != nil {
			byGeneration[generation] = sequence
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range messages {
		if messages[i].Role == "user" {
			messages[i].WorkingTurns = byGeneration[messages[i].Generation]
		}
	}
	return nil
}
