package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func init() {
	ledger.Register(ledger.Migration{Version: 6, Name: "retained-provider-stop", SQL: []string{
		`CREATE TABLE provider_recovery_stops (
		 command_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL UNIQUE,
		 attempt_operation_id TEXT NOT NULL REFERENCES provider_attempts(operation_id),
		 intent_json TEXT NOT NULL, interrupt_reserved INTEGER NOT NULL DEFAULT 0,
		 result_json TEXT)`,
		`CREATE UNIQUE INDEX recovery_stop_one_interrupt ON provider_recovery_stops(attempt_operation_id) WHERE interrupt_reserved=1`,
	}})
}

func (s *Store) LoadRecoveryStop(ctx context.Context, commandID seam.OpaqueID) (*seam.RecoveryStopIntent, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var raw string
	var result sql.NullString
	var reserved int
	err = tx.QueryRow(ctx, `SELECT s.intent_json,s.result_json,(SELECT count(*) FROM provider_recovery_stops p WHERE p.attempt_operation_id=s.attempt_operation_id AND p.interrupt_reserved=1) FROM provider_recovery_stops s WHERE s.command_id=?`, string(commandID)).Scan(&raw, &result, &reserved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var intent seam.RecoveryStopIntent
	if err := json.Unmarshal([]byte(raw), &intent); err != nil {
		return nil, err
	}
	intent.InterruptReserved = reserved > 0
	if result.Valid {
		if err := json.Unmarshal([]byte(result.String), &intent.Reply); err != nil {
			return nil, err
		}
	}
	return &intent, nil
}

func (s *Store) BeginRecoveryStop(ctx context.Context, intent seam.RecoveryStopIntent) (seam.RecoveryStopIntent, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return intent, err
	}
	defer tx.Rollback()
	r := intent.Request
	if err := validateStopTarget(ctx, tx, intent); err != nil {
		return intent, err
	}
	var commandUsed int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM operations WHERE command_id=?`, string(r.CommandID)).Scan(&commandUsed); err != nil {
		return intent, err
	}
	if commandUsed != 0 {
		return intent, errors.New("stop requires a new recovery command identity")
	}
	var observation int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM provider_recovery_events WHERE event_id=? AND operation_id=? AND conversation_id=? AND head_id=? AND generation=? AND event_kind='inspection'`, string(r.ObservationID), string(r.AttemptOperationID), string(r.ConversationID), string(r.ExpectedHeadID), r.ExpectedGeneration).Scan(&observation); err != nil {
		return intent, err
	}
	if observation != 1 {
		return intent, errors.New("stop observation does not belong to the accepted attempt and head")
	}
	raw, err := json.Marshal(intent)
	if err != nil {
		return intent, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_stops(command_id,operation_id,attempt_operation_id,intent_json) VALUES(?,?,?,?)`, string(r.CommandID), string(intent.OperationID), string(r.AttemptOperationID), string(raw))
	if err != nil {
		return intent, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_events(event_id,operation_id,conversation_id,head_id,generation,event_kind,observation_json,created_at,action_command_id,result_json) VALUES(?,?,?,?,?,'stop_intent',?,?,?,'{}')`, string(seam.NewOpaqueID()), string(r.AttemptOperationID), string(r.ConversationID), string(r.ExpectedHeadID), r.ExpectedGeneration, string(raw), intent.CreatedAt.Format(time.RFC3339Nano), string(r.CommandID))
	if err != nil {
		return intent, err
	}
	var reserved int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM provider_recovery_stops WHERE attempt_operation_id=? AND interrupt_reserved=1`, string(r.AttemptOperationID)).Scan(&reserved); err != nil {
		return intent, err
	}
	intent.InterruptReserved = reserved > 0
	return intent, tx.Commit()
}

// Recheck durable coordinates immediately before reserving the sole possible
// interrupt. A crash after this commit must reconcile, never repeat the effect.
func (s *Store) ReserveRecoveryInterrupt(ctx context.Context, commandID seam.OpaqueID) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRow(ctx, `SELECT intent_json FROM provider_recovery_stops WHERE command_id=?`, string(commandID)).Scan(&raw); err != nil {
		return err
	}
	var intent seam.RecoveryStopIntent
	if err := json.Unmarshal([]byte(raw), &intent); err != nil {
		return err
	}
	if err := validateStopTarget(ctx, tx, intent); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE provider_recovery_stops SET interrupt_reserved=1 WHERE command_id=? AND interrupt_reserved=0 AND NOT EXISTS(SELECT 1 FROM provider_recovery_stops WHERE attempt_operation_id=? AND interrupt_reserved=1)`, string(commandID), string(intent.Request.AttemptOperationID))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("an interrupt is already reserved; reconcile without another interrupt")
	}
	if err := appendStopEvent(ctx, tx, intent, seam.NewOpaqueID(), "stop_interrupt_reserved", raw, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func validateStopTarget(ctx context.Context, tx *ledger.WriteTx, intent seam.RecoveryStopIntent) error {
	r := intent.Request
	head, err := readHead(ctx, tx, string(r.ConversationID))
	if err != nil {
		return err
	}
	if head.HeadID != string(r.ExpectedHeadID) || head.Generation != int64(r.ExpectedGeneration) {
		return errors.New("stop conversation head changed")
	}
	var sessionJSON, decisionJSON string
	if err := tx.QueryRow(ctx, `SELECT session_json,decision_json FROM provider_attempts WHERE operation_id=? AND conversation_id=? AND accepted_head=? AND state='pending'`, string(r.AttemptOperationID), string(r.ConversationID), head.HeadID).Scan(&sessionJSON, &decisionJSON); err != nil {
		return err
	}
	var session seam.ProviderSession
	var decision seam.ContinuationDecision
	if err := json.Unmarshal([]byte(sessionJSON), &session); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(decisionJSON), &decision); err != nil {
		return err
	}
	if session.ProviderSessionID != intent.Session.ProviderSessionID || session.ProviderTurnID != intent.Session.ProviderTurnID || decision.CredentialSource != intent.CredentialSource || intent.CredentialSource == "" {
		return errors.New("stop provider coordinates or profile affinity changed")
	}
	return nil
}

func appendStopEvent(ctx context.Context, tx *ledger.WriteTx, intent seam.RecoveryStopIntent, eventID seam.OpaqueID, kind, evidence string, reply []byte) error {
	r := intent.Request
	_, err := tx.Exec(ctx, `INSERT INTO provider_recovery_events(event_id,operation_id,conversation_id,head_id,generation,event_kind,observation_json,created_at,result_json) VALUES(?,?,?,?,?,?,?,?,?)`, string(eventID), string(r.AttemptOperationID), string(r.ConversationID), string(r.ExpectedHeadID), r.ExpectedGeneration, kind, evidence, time.Now().UTC().Format(time.RFC3339Nano), string(reply))
	return err
}
