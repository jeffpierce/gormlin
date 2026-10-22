package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) resolvePolicyParkActivationTx(ctx context.Context, q projectionQuery, activation Activation, out seam.AlertActivation) (seam.AlertActivation, error) {
	var migration string
	err := q.QueryRow(ctx, `SELECT name FROM ledger_migrations WHERE version=104`).Scan(&migration)
	if err == sql.ErrNoRows {
		out.Reason = "The policy park this notification named is unavailable."
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if migration != "conversation-policy-parks" {
		return out, fmt.Errorf("alerts: migration 104 is %q, not conversation-policy-parks", migration)
	}
	var principal string
	if err = q.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return out, err
	}
	var rowPrincipal, conversation, operation, attempt, state, reason, created, projection string
	err = q.QueryRow(ctx, `SELECT p.principal_id,p.conversation_id,p.operation_id,p.attempt_id,p.state,p.reason,p.created_at,u.projection_json
		FROM conversation_policy_parks p JOIN usage_attempts u ON u.attempt_id=p.attempt_id WHERE p.park_id=?`, activation.PolicyParkID).
		Scan(&rowPrincipal, &conversation, &operation, &attempt, &state, &reason, &created, &projection)
	if errors.Is(err, sql.ErrNoRows) {
		out.Reason = "The policy park this notification named is no longer retained."
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if rowPrincipal != principal {
		return out, fmt.Errorf("alerts: policy park activation principal does not match the conversation catalog")
	}
	if conversation != activation.ConversationID || operation != activation.OperationID || attempt != activation.PolicyParkID ||
		activation.EventID != "policy-park:"+activation.PolicyParkID {
		out.Reason = "The policy park this notification named has a different retained identity."
		return out, nil
	}
	var usage seam.UsageAttemptView
	if err = json.Unmarshal([]byte(projection), &usage); err != nil {
		return out, err
	}
	if err = validatePolicyParkEventSource(ctx, q, activation.PolicyParkID, conversation, operation, attempt, state, reason, created, usage); err != nil {
		return out, err
	}
	switch state {
	case "parked", "ready", "resuming", "cancel_requested":
		events, eventErr := s.eventsTx(ctx, q)
		if eventErr != nil {
			return out, eventErr
		}
		for _, event := range events {
			if event.ID == activation.EventID && event.PolicyParkID == activation.PolicyParkID &&
				event.OperationID == operation && event.ConversationID == conversation {
				out.Target = seam.AlertActivationAvailable
				out.Reason = ""
				return out, nil
			}
		}
		out.Reason = "The policy park notification target is no longer active."
	case "superseded":
		out.Target = seam.AlertActivationReplaced
		out.Reason = "The policy park notification was replaced."
	case "resumed", "cancelled", "settled":
		out.Target = seam.AlertActivationSettled
		out.Reason = "The policy park notification has been settled."
	default:
		return out, fmt.Errorf("alerts: retained policy park state %q is malformed", state)
	}
	return out, nil
}
