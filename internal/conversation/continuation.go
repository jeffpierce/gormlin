package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	ledger.Register(ledger.Migration{Version: 3, Name: "provider-attempt-continuity", SQL: []string{
		`CREATE TABLE provider_attempts (
		 operation_id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		 accepted_head TEXT NOT NULL, decision_json TEXT NOT NULL, session_json TEXT NOT NULL,
		 state TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX provider_attempts_conversation ON provider_attempts(conversation_id, state)`,
	}})
}

func readContinuation(ctx context.Context, tx *ledger.ReadTx, conversationID, headID string) (*seam.ContinuationSnapshot, error) {
	out := &seam.ContinuationSnapshot{}
	currentRows, err := tx.Query(ctx, `SELECT h.generation, c.standing_agent_id, o.operation_id, o.config_revision,
		r.receipt_id, r.receipt_json
		FROM conversation_heads h
		JOIN conversations c ON c.conversation_id = h.conversation_id
		JOIN operations o ON o.message_id = h.message_id AND o.conversation_id = h.conversation_id
		JOIN receipts r ON r.operation_id = o.operation_id
		WHERE h.conversation_id = ? AND h.head_id = ? AND o.state = 'completed' AND r.outcome = 'completed'`, conversationID, headID)
	if err != nil {
		return nil, err
	}
	var current committedHeadReceipt
	currentCount := 0
	for currentRows.Next() {
		currentCount++
		if currentCount > 1 {
			continue
		}
		if err := currentRows.Scan(&current.generation, &current.standingAgent, &current.operationID,
			&current.configRevision, &current.receiptID, &current.raw); err != nil {
			currentRows.Close()
			return nil, err
		}
	}
	if err := currentRows.Err(); err != nil {
		currentRows.Close()
		return nil, err
	}
	if err := currentRows.Close(); err != nil {
		return nil, err
	}
	if currentCount > 1 {
		setLegacyInstructionError(out, "native legacy attribution: current committed head has ambiguous completed receipts")
	} else if currentCount == 1 {
		var receipt seam.Receipt
		if err := json.Unmarshal([]byte(current.raw), &receipt); err != nil {
			setLegacyInstructionError(out, "native legacy attribution: current receipt is not valid JSON")
		} else {
			out.Receipt = &receipt
			if err := readNativeLegacyDefinitions(ctx, tx, conversationID, current, receipt, out); err != nil {
				return nil, err
			}
		}
	}

	rows, err := tx.Query(ctx, `SELECT operation_id FROM provider_attempts WHERE conversation_id = ? AND state = 'pending' ORDER BY created_at, operation_id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out.Pending = append(out.Pending, seam.OpaqueID(id))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out.Recovery, err = readRecoveryGrant(ctx, tx, conversationID)
	if err != nil {
		return out, err
	}
	out.NativeAbandon, err = readNativeAbandonContext(ctx, tx, conversationID, headID, int(current.generation))
	return out, err
}

func (s *Store) BeginProviderAttempt(ctx context.Context, attempt seam.ProviderAttempt) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	head, err := readHead(ctx, tx, string(attempt.Command.ConversationID))
	if err != nil {
		return err
	}
	if head.HeadID != string(attempt.Command.ConversationHeadID) || head.Generation != int64(attempt.Command.ExpectedConversationGeneration) {
		return &StaleGenerationError{Expected: int64(attempt.Command.ExpectedConversationGeneration), Current: head.Generation}
	}
	rows, err := tx.Query(ctx, `SELECT operation_id FROM provider_attempts WHERE conversation_id = ? AND state = 'pending' ORDER BY created_at, operation_id`, head.ConversationID)
	if err != nil {
		return err
	}
	var superseded []string
	for rows.Next() {
		var operationID string
		if err := rows.Scan(&operationID); err != nil {
			rows.Close()
			return err
		}
		superseded = append(superseded, operationID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, operationID := range superseded {
		if _, err := tx.Exec(ctx, `UPDATE provider_attempts SET state='superseded' WHERE operation_id=? AND state='pending'`, operationID); err != nil {
			return err
		}
	}
	decision, err := json.Marshal(attempt.Decision)
	if err != nil {
		return err
	}
	session, err := json.Marshal(attempt.Session)
	if err != nil {
		return err
	}
	command, err := json.Marshal(attempt.Command)
	if err != nil {
		return err
	}
	authority, err := json.Marshal(attempt.Authority)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_attempts(operation_id, conversation_id, accepted_head, decision_json, session_json, state, created_at, command_json, authority_json) VALUES(?,?,?,?,?,'pending',?,?,?)`,
		string(attempt.OperationID), head.ConversationID, head.HeadID, string(decision), string(session), time.Now().UTC().Format(time.RFC3339Nano), string(command), string(authority))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, operationID := range superseded {
		s.log.Info("conversation.provider_attempt.superseded", "module", "conversation", "operation_id", operationID, "superseded_by", attempt.OperationID)
	}
	return nil
}

func (s *Store) ObserveProviderTurn(ctx context.Context, operationID seam.OpaqueID, session seam.ProviderSession) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE provider_attempts SET session_json = ? WHERE operation_id = ? AND state = 'pending'`, string(raw), string(operationID))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("provider attempt observation has no pending owner")
	}
	return tx.Commit()
}
