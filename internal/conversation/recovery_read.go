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

func (s *Store) LoadRecoveryAttempts(ctx context.Context, conversationID, attemptID seam.OpaqueID) ([]seam.SavedProviderAttempt, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT operation_id, conversation_id, accepted_head, decision_json, session_json, state, command_json, authority_json FROM provider_attempts WHERE conversation_id = ? AND ((? = '' AND state = 'pending') OR operation_id = ?) ORDER BY created_at, operation_id`, string(conversationID), string(attemptID), string(attemptID))
	if err != nil {
		return nil, err
	}
	var attempts []seam.SavedProviderAttempt
	for rows.Next() {
		var a seam.SavedProviderAttempt
		var decision, session string
		var command, authority sql.NullString
		if err := rows.Scan(&a.OperationID, &a.ConversationID, &a.AcceptedHead, &decision, &session, &a.State, &command, &authority); err != nil {
			rows.Close()
			return nil, err
		}
		for _, field := range []struct {
			raw string
			dst any
		}{{decision, &a.Decision}, {session, &a.Session}} {
			if err := json.Unmarshal([]byte(field.raw), field.dst); err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode attempt metadata: %w", err)
			}
		}
		if command.Valid {
			if err := json.Unmarshal([]byte(command.String), &a.Command); err != nil {
				rows.Close()
				return nil, err
			}
		}
		if authority.Valid {
			if err := json.Unmarshal([]byte(authority.String), &a.Authority); err != nil {
				rows.Close()
				return nil, err
			}
		}
		attempts = append(attempts, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range attempts {
		a := &attempts[i]
		a.LocalOutcome = "unrecorded"
		var raw string
		err := tx.QueryRow(ctx, `SELECT receipt_json FROM receipts WHERE operation_id = ? ORDER BY created_at DESC, receipt_id DESC LIMIT 1`, string(a.OperationID)).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var r seam.Receipt
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		a.LocalOutcome = string(r.Outcome)
		// Only this attempt's receipt can supply legacy affinity. It cannot
		// recover a missing request body or imply that a crash was cancelled.
		if a.Authority == nil && r.ActualBinding != nil && r.CredentialReferenceID != nil && r.CredentialGeneration != nil {
			a.Authority = &seam.AttemptAuthority{AgentDefinition: r.AgentDefinition, NativeHome: r.NativeHome, OperationID: r.OperationID, TraceID: r.TraceID, ReceiptID: r.ReceiptID, AcceptedAt: r.Timing.AcceptedAt, Binding: *r.ActualBinding, RouteModel: r.ActualRouteModel, CredentialReferenceID: *r.CredentialReferenceID, CredentialGeneration: *r.CredentialGeneration}
		}
	}
	return attempts, nil
}

func (s *Store) LoadRecoveryAction(ctx context.Context, request seam.RecoveryContinueRequest) (*seam.RecoveryContinueReply, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	return readRecoveryActionTx(ctx, tx, request)
}

func readRecoveryGrant(ctx context.Context, tx *ledger.ReadTx, conversationID string) (*seam.RecoveryGrant, error) {
	var g seam.RecoveryGrant
	var binding string
	err := tx.QueryRow(ctx, `SELECT event_id, head_id, generation, binding_json, credential_source FROM provider_recovery_grants WHERE conversation_id = ? AND state = 'pending'`, conversationID).Scan(&g.EventID, &g.HeadID, &g.Generation, &binding, &g.CredentialSource)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(binding), &g.Binding); err != nil {
		return nil, err
	}
	var observationJSON string
	if err := tx.QueryRow(ctx, `SELECT observation_json FROM provider_recovery_events WHERE event_id=? AND conversation_id=? AND head_id=? AND generation=? AND event_kind='continue_saved'`, string(g.EventID), conversationID, string(g.HeadID), g.Generation).Scan(&observationJSON); err != nil {
		return nil, fmt.Errorf("recovery grant observation unavailable: %w", err)
	}
	var observation seam.RecoveryObservation
	if err := json.Unmarshal([]byte(observationJSON), &observation); err != nil {
		return nil, err
	}
	if observation.CredentialSource != g.CredentialSource {
		return nil, fmt.Errorf("recovery grant source changed")
	}
	g.NativeHome = observation.NativeHome
	if !g.NativeHome.IsZero() && g.NativeHome.Validate() != nil {
		return nil, fmt.Errorf("recovery grant home is invalid")
	}
	return &g, nil
}
