package alerts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveActivation decides what an activation identity currently points at.
//
// Everything is read on one ledger snapshot, so the hold state and the retained
// event projection cannot disagree across two reads. The resolution order is
// deliberate: a hold's current state outranks the event's retention, because a
// ruled hold's creation event stays retained forever and reporting that as
// "available" would send the operator to a decision they already made.
func (s *Store) ResolveActivation(ctx context.Context, activation Activation) (seam.AlertActivation, error) {
	out := seam.AlertActivation{
		EventID: activation.EventID, EventKind: activation.EventKind,
		HoldID: activation.HoldID, HoldGeneration: activation.HoldGeneration,
		RunID: activation.RunID, TaskID: activation.TaskID, AttemptID: activation.AttemptID,
		PolicyParkID: activation.PolicyParkID, OperationID: activation.OperationID, ConversationID: activation.ConversationID,
		Target: seam.AlertActivationUnavailable,
	}
	if s == nil || s.ledger == nil {
		out.Reason = "The alerts projection authority is unavailable."
		return out, fmt.Errorf("alerts: projection authority unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		out.Reason = "The alerts ledger snapshot is unavailable."
		return out, err
	}
	defer tx.Close()
	if activation.PolicyParkID != "" {
		return s.resolvePolicyParkActivationTx(ctx, tx, activation, out)
	}

	if activation.HoldID != "" {
		state, generation, holdErr := holdStateTx(ctx, tx, activation.HoldID)
		switch {
		case errors.Is(holdErr, sql.ErrNoRows):
			out.Reason = "The hold this notification named is no longer retained."
			return out, nil
		case holdErr != nil:
			out.Reason = "The current state of this hold is unavailable."
			return out, holdErr
		}
		out.HoldState, out.CurrentHoldGeneration = state, generation
		if state != holdStateOpen {
			out.Target = seam.AlertActivationSettled
			return out, nil
		}
		if activation.HoldGenerationSet && generation != activation.HoldGeneration {
			out.Target = seam.AlertActivationReplaced
			return out, nil
		}
	}

	events, err := s.eventsTx(ctx, tx)
	if err != nil {
		out.Reason = "Retained alert events are unavailable."
		return out, err
	}
	for _, event := range events {
		if event.ID != activation.EventID {
			continue
		}
		out.Target = seam.AlertActivationAvailable
		// The event's own retained coordinates win over the notification's: the
		// notification is older than this read, and navigation must land on what
		// the ledger says now for the exact event it named.
		out.EventKind, out.RunID, out.TaskID, out.AttemptID = event.EventKind, event.RunID, event.TaskID, event.AttemptID
		return out, nil
	}
	out.Reason = "The event this notification named is no longer retained."
	return out, nil
}

// holdStateOpen is the only hold state that still waits for an operator ruling.
// ruled, cancel_requested and released have all been settled by someone.
const holdStateOpen = "open"

func holdStateTx(ctx context.Context, q projectionQuery, holdID string) (string, int64, error) {
	var state string
	var generation int64
	err := q.QueryRow(ctx, "SELECT state,generation FROM dag_holds WHERE hold_id=?", holdID).Scan(&state, &generation)
	return state, generation, err
}
