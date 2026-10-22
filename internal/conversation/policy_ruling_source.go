package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyHistoricalPolicyPark(ctx context.Context, q policyRulingQueryer, parkID, principal seam.OpaqueID) (policyParkOwner, seam.OpaqueID, seam.UsageAttemptView, error) {
	var owner policyParkOwner
	var savedPrincipal, conversation, operation, attempt, state, reason, ownerRaw, projection string
	err := q.QueryRow(ctx, `SELECT p.principal_id,p.conversation_id,p.operation_id,p.attempt_id,p.state,p.reason,p.owner_json,u.projection_json
		FROM conversation_policy_parks p JOIN usage_attempts u ON u.attempt_id=p.attempt_id WHERE p.park_id=?`, string(parkID)).Scan(
		&savedPrincipal, &conversation, &operation, &attempt, &state, &reason, &ownerRaw, &projection)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return owner, "", seam.UsageAttemptView{}, policyParkMalformed("policy_ruling_park_missing", err)
		}
		return owner, "", seam.UsageAttemptView{}, err
	}
	if savedPrincipal != string(principal) || attempt != string(parkID) || !validPolicyParkState(state) {
		return owner, "", seam.UsageAttemptView{}, policyParkMalformed("policy_ruling_park_row_invalid", nil)
	}
	var view seam.UsageAttemptView
	if json.Unmarshal([]byte(projection), &view) != nil || json.Unmarshal([]byte(ownerRaw), &owner) != nil || owner.PrincipalID != principal ||
		view.Attribution.AttemptID != parkID || view.Attribution.OperationID != seam.OpaqueID(operation) ||
		view.Attribution.ConversationID != seam.OpaqueID(conversation) || view.Reason != reason {
		return owner, "", seam.UsageAttemptView{}, policyParkMalformed("policy_ruling_park_source_invalid", nil)
	}
	if err = qualifyPolicyParkBoundary(view, parkID); err != nil {
		return owner, "", seam.UsageAttemptView{}, err
	}
	if err = qualifyRetainedRequestDecision(ctx, q, view); err != nil {
		return owner, "", seam.UsageAttemptView{}, err
	}
	if err = verifyPolicyParkOwnerSource(ctx, q, principal, view, owner); err != nil {
		return owner, "", seam.UsageAttemptView{}, err
	}
	return owner, seam.OpaqueID(operation), view, nil
}

func validPolicyParkState(state string) bool {
	return policyParkIsActive(state) || state == "resumed" || state == "cancelled" || state == "superseded" || state == "settled"
}

func verifyPolicyParkOwnerSource(ctx context.Context, q policyRulingQueryer, principal seam.OpaqueID, view seam.UsageAttemptView, saved policyParkOwner) error {
	a := view.Attribution
	var operation, command, conversation, head string
	var generation int
	if err := q.QueryRow(ctx, `SELECT operation_id,command_id,conversation_id,expected_head_id,expected_generation FROM dispatch_intents WHERE operation_id=?`,
		string(a.OperationID)).Scan(&operation, &command, &conversation, &head, &generation); err != nil {
		return err
	}
	accepted, origin, err := readAcceptedDispatch(ctx, q, a.OperationID)
	if err != nil {
		return err
	}
	endpoint := origin.Endpoint
	if (origin.Kind != "local-gui" && origin.Kind != "work") || endpoint.EndpointID == "" || endpoint.Generation <= 0 || endpoint.PrincipalID != principal ||
		(origin.Kind == "work" && (origin.Work == nil || origin.Work.Producer.PrincipalID != principal)) {
		return policyParkMalformed("policy_ruling_dispatch_owner_invalid", nil)
	}
	if accepted.SchemaVersion != seam.SchemaAccepted || accepted.State != seam.AcceptanceAccepted || accepted.ReceiptID == "" ||
		accepted.OperationID != a.OperationID || accepted.CommandID != a.CommandID || accepted.TraceID != a.TraceID ||
		accepted.ConversationID != a.ConversationID || accepted.ConversationHeadID != a.HeadID ||
		accepted.ExpectedConversationGeneration != a.Generation || accepted.StandingAgentID != a.StandingAgentID ||
		accepted.MessageID != a.MessageID || accepted.MessageGeneration != a.MessageGeneration ||
		!sameJSON(accepted.ConfigRevision, a.ConfigRevision) || operation != string(a.OperationID) || command != string(a.CommandID) ||
		conversation != string(a.ConversationID) || head != string(a.HeadID) || generation != a.Generation {
		return policyParkMalformed("policy_ruling_dispatch_source_mismatch", nil)
	}
	if err = qualifyAcceptedPolicyProvider(ctx, q, accepted, view); err != nil {
		return err
	}
	want := policyParkOwner{PrincipalID: principal, Endpoint: endpoint, OperationID: a.OperationID, CommandID: a.CommandID, TraceID: a.TraceID,
		ConversationID: a.ConversationID, HeadID: a.HeadID, Generation: a.Generation, StandingAgentID: a.StandingAgentID,
		MessageID: a.MessageID, MessageGeneration: a.MessageGeneration, ConfigRevision: a.ConfigRevision,
		SelectedBinding: accepted.SelectedBinding, SelectedRouteModel: accepted.SelectedRouteModel}
	if !sameJSON(want, saved) {
		return policyParkMalformed("policy_ruling_owner_source_mismatch", nil)
	}
	return nil
}
