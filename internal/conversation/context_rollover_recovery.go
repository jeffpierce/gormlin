package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) reconcileRolloverSource(ctx context.Context, commandID seam.OpaqueID) error {
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var phase, operationID string
	err = read.QueryRow(ctx, `SELECT phase,source_operation_id FROM conversation_context_rollovers WHERE command_id=?`, string(commandID)).Scan(&phase, &operationID)
	closeErr := read.Close()
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if phase != "handoff_ready" || operationID == "" {
		return nil
	}
	readOrigin, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var raw string
	err = readOrigin.QueryRow(ctx, `SELECT origin_json FROM dispatch_intents WHERE operation_id=? AND active=1`, operationID).Scan(&raw)
	closeErr = readOrigin.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return closeErr
	}
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	var origin seam.AcceptedOrigin
	if err = json.Unmarshal([]byte(raw), &origin); err != nil {
		return fmt.Errorf("decode rollover source origin: %w", err)
	}
	if origin.Work != nil {
		return s.healWorkOriginDispatch(ctx, operationID)
	}
	_, err = s.healActiveDispatch(ctx, operationID)
	return err
}

// healWorkOriginDispatch uses the same host activity probe and durable
// interrupted-settlement owner as GUI dispatches, while retaining work's
// accepted Work provenance instead of inventing a SurfaceEndpoint.
func (s *Store) healWorkOriginDispatch(ctx context.Context, operationID string) error {
	if s.dispatchActivityReader == nil {
		return interruptedRetryError{Cause: "dispatch_activity_unavailable"}
	}
	active, err := s.dispatchActivityReader.IsOperationActive(ctx, seam.OpaqueID(operationID))
	if err != nil {
		return interruptedRetryError{Cause: "dispatch_activity_failed", Err: err}
	}
	if active {
		return nil
	}
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var intent interruptedIntent
	err = read.QueryRow(ctx, `SELECT operation_id,state,origin_json,command_json,accepted_json FROM dispatch_intents WHERE operation_id=? AND active=1`, operationID).
		Scan(&intent.operationID, &intent.state, &intent.originJSON, &intent.commandJSON, &intent.acceptedJSON)
	closeErr := read.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return closeErr
	}
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var latest interruptedIntent
	err = tx.QueryRow(ctx, `SELECT operation_id,state,origin_json,command_json,accepted_json FROM dispatch_intents WHERE operation_id=? AND active=1`, operationID).
		Scan(&latest.operationID, &latest.state, &latest.originJSON, &latest.commandJSON, &latest.acceptedJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = settleInterruptedTx(ctx, tx, latest, "conversation.journal", "dispatch_not_in_flight", "The prior work operation is no longer active in this host.", s.transcriptFiles); err != nil {
		return interruptedRetryError{Cause: "settlement_write_failed", Err: err}
	}
	if err = tx.Commit(); err != nil {
		return interruptedRetryError{Cause: "settlement_commit_failed", Err: err}
	}
	s.log.Warn("conversation.dispatch.interrupted_settled", "module", "conversation", "operation_id", operationID,
		"prior_state", latest.state, "cause_type", "dispatch_not_in_flight", "receipt", true, "source_kind", "work")
	return nil
}
