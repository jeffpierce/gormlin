package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchStatesTx shares hydration's transcript/frame snapshot. The partial
// unique index permits at most one active intent per conversation; LIMIT 2
// detects an invalid ledger explicitly instead of silently choosing an owner.
func dispatchStatesTx(ctx context.Context, tx *ledger.ReadTx, coord seam.AttachmentCoordinate) ([]seam.DispatchStateView, error) {
	rows, err := tx.Query(ctx, `SELECT operation_id,command_id,state,active,expected_head_id,expected_generation,
		accepted_at,effect_started_at,origin_json FROM dispatch_intents
		WHERE conversation_id=? AND active=1 ORDER BY accepted_at,operation_id LIMIT 2`, coord.ConversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := make([]seam.DispatchStateView, 0, 1)
	for rows.Next() {
		var view seam.DispatchStateView
		var accepted, originJSON string
		var started sql.NullString
		if err := rows.Scan(&view.OperationID, &view.CommandID, &view.State, &view.Active,
			&view.ExpectedHeadID, &view.ExpectedGeneration, &accepted, &started, &originJSON); err != nil {
			return nil, err
		}
		if view.AcceptedAt, err = time.Parse(time.RFC3339Nano, accepted); err != nil {
			return nil, fmt.Errorf("dispatch state %s: invalid accepted timestamp", view.OperationID)
		}
		if started.Valid {
			stamp, err := time.Parse(time.RFC3339Nano, started.String)
			if err != nil {
				return nil, fmt.Errorf("dispatch state %s: invalid effect marker timestamp", view.OperationID)
			}
			view.EffectStartedAt = &stamp
		}
		var origin struct {
			Endpoint seam.SurfaceEndpoint `json:"endpoint"`
		}
		if err := json.Unmarshal([]byte(originJSON), &origin); err != nil {
			return nil, fmt.Errorf("dispatch state %s: invalid saved origin", view.OperationID)
		}
		if origin.Endpoint.EndpointID == "" || origin.Endpoint.Generation < 1 {
			return nil, fmt.Errorf("dispatch state %s: saved endpoint coordinate missing", view.OperationID)
		}
		// Ownership in this view describes the current execution incarnation.
		// Keep the accepted origin above immutable: a durable cold claim can
		// move execution to another registered endpoint without rewriting the
		// original acceptance provenance.
		owner := origin.Endpoint
		claimed, hasClaim, err := policyExecutionEndpointTx(ctx, tx, view.OperationID)
		if err != nil {
			return nil, fmt.Errorf("dispatch state %s: current executor qualification failed: %w", view.OperationID, err)
		}
		if hasClaim {
			if !validPolicyExecutorEndpoint(owner) || claimed.PrincipalID != owner.PrincipalID {
				return nil, policyParkMalformed("dispatch_state_executor_provenance_mismatch", nil)
			}
			// A closed endpoint remains a valid liveness observation. It simply
			// will not compare equal to a current open attachment.
			if _, err := endpointStateTx(ctx, tx, claimed); err != nil {
				return nil, err
			}
			owner = claimed
		}
		view.OwningEndpointID = owner.EndpointID
		view.OwningEndpointGeneration = owner.Generation
		view.SameEndpoint = owner == coord.Endpoint
		views = append(views, view)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(views) > 1 {
		return nil, journalError(seam.CodeProtocolUnqualified, "multiple_active_dispatches", "The conversation has conflicting retained dispatch owners.")
	}
	return views, nil
}
