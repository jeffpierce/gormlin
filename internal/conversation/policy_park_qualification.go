package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyParkQueryer interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

type policyParkOwner struct {
	PrincipalID        seam.OpaqueID              `json:"principal_id"`
	Endpoint           seam.SurfaceEndpoint       `json:"endpoint"`
	OperationID        seam.OpaqueID              `json:"operation_id"`
	CommandID          seam.OpaqueID              `json:"command_id"`
	TraceID            seam.OpaqueID              `json:"trace_id"`
	ConversationID     seam.OpaqueID              `json:"conversation_id"`
	HeadID             seam.OpaqueID              `json:"head_id"`
	Generation         int                        `json:"generation"`
	StandingAgentID    seam.OpaqueID              `json:"standing_agent_id"`
	MessageID          seam.OpaqueID              `json:"message_id"`
	MessageGeneration  int                        `json:"message_generation"`
	ConfigRevision     seam.ConfigRevision        `json:"config_revision"`
	SelectedBinding    seam.BindingCoordinate     `json:"selected_binding"`
	SelectedRouteModel *seam.RouteModelCoordinate `json:"selected_route_model,omitempty"`
}

type policyParkDispatch struct {
	Accepted seam.Accepted
	Endpoint seam.SurfaceEndpoint
	Owner    policyParkOwner
}

func qualifyPolicyParkTx(ctx context.Context, q policyParkQueryer, operationID, attemptID seam.OpaqueID) (bool, error) {
	var state, principal, conversation, storedOperation, storedAttempt, projection, ownerRaw string
	err := q.QueryRow(ctx, `SELECT p.state,p.principal_id,p.conversation_id,p.operation_id,p.attempt_id,u.projection_json,p.owner_json
		FROM conversation_policy_parks p JOIN usage_attempts u ON u.attempt_id=p.attempt_id
		WHERE p.park_id=? AND p.operation_id=? AND p.attempt_id=?`, string(attemptID), string(operationID), string(attemptID)).
		Scan(&state, &principal, &conversation, &storedOperation, &storedAttempt, &projection, &ownerRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !policyParkIsActive(state) {
		return false, nil
	}
	var view seam.UsageAttemptView
	if err := json.Unmarshal([]byte(projection), &view); err != nil {
		return false, policyParkMalformed("usage_projection_invalid", err)
	}
	if err := qualifyPolicyParkBoundary(view, attemptID); err != nil {
		return false, err
	}
	if err := qualifyRetainedRequestDecision(ctx, q, view); err != nil {
		return false, err
	}
	if view.Attribution.OperationID != operationID || view.Attribution.ConversationID != seam.OpaqueID(conversation) || seam.OpaqueID(principal) == "" ||
		storedOperation != string(operationID) || storedAttempt != string(attemptID) {
		return false, policyParkMalformed("park_usage_identity_mismatch", nil)
	}
	var principalRow string
	if err := q.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principalRow); err != nil {
		return false, err
	}
	if principalRow != principal {
		return false, catalogError(seam.CodeAttachmentStale, "park_principal_mismatch", "The policy park belongs to a different conversation principal.")
	}
	dispatch, err := qualifyPolicyParkDispatch(ctx, q, view, seam.OpaqueID(principal), nil)
	if err != nil {
		return false, err
	}
	var owner policyParkOwner
	if len(ownerRaw) > maxJournalPayload || json.Unmarshal([]byte(ownerRaw), &owner) != nil || !sameJSON(dispatch.Owner, owner) {
		return false, policyParkMalformed("park_owner_source_mismatch", nil)
	}
	var active int
	if err := q.QueryRow(ctx, `SELECT active FROM dispatch_intents WHERE operation_id=?`, string(operationID)).Scan(&active); err != nil {
		return false, err
	}
	return active == 1, nil
}

func qualifyPolicyParkBoundary(view seam.UsageAttemptView, attemptID seam.OpaqueID) error {
	a := view.Attribution
	if a.Historical || a.AttemptID != attemptID || view.Outcome != string(seam.OutcomeHeld) || view.FinishedAt == nil ||
		!view.FinishedAt.Equal(a.AdmittedAt) ||
		!view.NoEffectQualified || view.EffectAt != nil || view.DispatchedAt != nil {
		return policyParkMalformed("usage_not_pending_no_effect_hold", nil)
	}
	countHeld := view.PolicyDecision != nil && view.PolicyDecision.AttemptID == attemptID &&
		view.PolicyDecision.Outcome == "held" && view.PolicyDecision.Rule != nil && view.PolicyDecision.Rule.Enabled &&
		view.PolicyDecision.PolicyID == view.PolicyDecision.Rule.PolicyID &&
		view.PolicyDecision.Rule.RequestLimit >= 0 && view.PolicyDecision.OccupiedBefore >= view.PolicyDecision.Rule.RequestLimit
	timeHeld := view.TimePolicyDecision != nil && view.TimePolicyDecision.AttemptID == attemptID &&
		view.TimePolicyDecision.Outcome == "held" && view.TimePolicyDecision.Rule != nil && view.TimePolicyDecision.Rule.Enabled &&
		view.TimePolicyDecision.PolicyID == view.TimePolicyDecision.Rule.PolicyID && view.TimePolicyDecision.Summary != nil &&
		view.TimePolicyDecision.Rule.LimitMilliseconds >= 0 &&
		view.TimePolicyDecision.Summary.ElapsedMilliseconds >= view.TimePolicyDecision.Rule.LimitMilliseconds &&
		view.TimePolicyDecision.DecisionID != "" && qualifiedPolicyRevision(view, view.TimePolicyDecision.ConfigRevision, view.TimePolicyDecision.PolicyID, "time") &&
		view.TimePolicyDecision.CreatedAt.Equal(a.AdmittedAt) && seam.UsageMatchesPolicyScope(a, view.TimePolicyDecision.Rule.Scope) &&
		view.TimePolicyDecision.Summary.Scope == view.TimePolicyDecision.Rule.Scope &&
		view.TimePolicyDecision.Summary.WindowStart.Equal(view.TimePolicyDecision.Rule.WindowStart) &&
		view.TimePolicyDecision.Summary.WindowEnd.Equal(view.TimePolicyDecision.Rule.WindowEnd)
	moneyHeld := qualifiedMoneyParkDecision(view, attemptID)
	if !countHeld && !timeHeld && !moneyHeld {
		return policyParkMalformed("usage_has_no_held_policy_decision", nil)
	}
	allowedReason := view.Reason == "request_limit_reached" && countHeld ||
		view.Reason == "elapsed_time_limit_reached" && timeHeld ||
		view.Reason == "estimated_money_limit_reached" && moneyHeld
	if !allowedReason {
		return policyParkMalformed("usage_hold_reason_mismatch", nil)
	}
	return nil
}

func qualifyRetainedRequestDecision(ctx context.Context, q policyParkQueryer, view seam.UsageAttemptView) error {
	d := view.PolicyDecision
	if d == nil || d.AttemptID != view.Attribution.AttemptID || !qualifiedPolicyRevision(view, d.ConfigRevision, d.PolicyID, "count") ||
		d.CreatedAt.IsZero() || !d.CreatedAt.Equal(view.Attribution.AdmittedAt) ||
		(d.Rule != nil && !seam.UsageMatchesPolicyScope(view.Attribution, d.Rule.Scope)) {
		return policyParkMalformed("usage_request_decision_missing", nil)
	}
	if err := qualifyRetainedPolicyOverrides(ctx, q, view); err != nil {
		return err
	}
	var decisionID, revision, policyID, outcome, ruleJSON, scopeJSON string
	var occupied int64
	var requestLimit sql.NullInt64
	var reserved, effectMarked int
	var released sql.NullInt64
	err := q.QueryRow(ctx, `SELECT decision_id,config_revision,policy_id,outcome,occupied_before,rule_json,scope_json,request_limit,reserved,effect_marked,released_at
		FROM usage_policy_decisions WHERE attempt_id=?`, string(d.AttemptID)).
		Scan(&decisionID, &revision, &policyID, &outcome, &occupied, &ruleJSON, &scopeJSON, &requestLimit, &reserved, &effectMarked, &released)
	if errors.Is(err, sql.ErrNoRows) {
		return policyParkMalformed("usage_request_decision_not_retained", err)
	}
	if err != nil {
		return err
	}
	wantRule, marshalErr := json.Marshal(d.Rule)
	wantScope, scopeErr := json.Marshal(seam.UsagePolicyScope(view.Attribution))
	limitMatches := !requestLimit.Valid && d.Rule == nil || requestLimit.Valid && d.Rule != nil && requestLimit.Int64 == d.Rule.RequestLimit
	if marshalErr != nil || decisionID != string(d.DecisionID) || revision != d.ConfigRevision.String() ||
		policyID != d.PolicyID || outcome != d.Outcome || occupied != d.OccupiedBefore || !reflect.DeepEqual(ruleJSON, string(wantRule)) ||
		scopeErr != nil || !reflect.DeepEqual(scopeJSON, string(wantScope)) || !limitMatches ||
		reserved != 0 || effectMarked != 0 || released.Valid {
		return policyParkMalformed("usage_request_decision_mismatch", marshalErr)
	}
	return nil
}

func qualifyPolicyParkDispatch(ctx context.Context, q policyParkQueryer, view seam.UsageAttemptView, principal seam.OpaqueID, current *seam.SurfaceEndpoint) (policyParkDispatch, error) {
	var out policyParkDispatch
	var operation, command, conversation, head, state string
	var generation, active int
	err := q.QueryRow(ctx, `SELECT operation_id,command_id,conversation_id,expected_head_id,expected_generation,state,active
		FROM dispatch_intents WHERE operation_id=?`, string(view.Attribution.OperationID)).
		Scan(&operation, &command, &conversation, &head, &generation, &state, &active)
	if err != nil {
		return out, err
	}
	if (state != "accepted" && state != "started") || active != 1 {
		return out, policyParkMalformed("dispatch_source_invalid", nil)
	}
	accepted, origin, err := readAcceptedDispatch(ctx, q, seam.OpaqueID(operation))
	if err != nil {
		return out, err
	}
	endpoint := origin.Endpoint
	if (origin.Kind != "local-gui" && origin.Kind != "work") || endpoint.EndpointID == "" ||
		endpoint.Generation <= 0 || endpoint.PrincipalID != principal {
		return out, policyParkMalformed("dispatch_origin_invalid", nil)
	}
	if origin.Kind == "work" && (origin.Work == nil || origin.Work.Producer.PrincipalID != principal) {
		return out, policyParkMalformed("dispatch_work_origin_invalid", nil)
	}
	a := view.Attribution
	if accepted.SchemaVersion != seam.SchemaAccepted || accepted.State != seam.AcceptanceAccepted ||
		accepted.ReceiptID == "" || accepted.MessageID == "" ||
		accepted.OperationID != a.OperationID || accepted.CommandID != a.CommandID || accepted.TraceID != a.TraceID ||
		accepted.ConversationID != a.ConversationID || accepted.ConversationHeadID != a.HeadID ||
		accepted.ExpectedConversationGeneration != a.Generation || accepted.StandingAgentID != a.StandingAgentID ||
		accepted.MessageID != a.MessageID || accepted.MessageGeneration != a.MessageGeneration ||
		!sameJSON(accepted.ConfigRevision, a.ConfigRevision) ||
		operation != string(a.OperationID) || command != string(a.CommandID) || conversation != string(a.ConversationID) ||
		head != string(a.HeadID) || generation != a.Generation {
		return out, policyParkMalformed("accepted_dispatch_identity_mismatch", nil)
	}
	if err = qualifyAcceptedPolicyProvider(ctx, q, accepted, view); err != nil {
		return out, err
	}
	if current != nil {
		if err := requirePolicyExecutionEndpointTx(ctx, q, a.OperationID, endpoint, *current); err != nil {
			return out, err
		}
	}
	out.Accepted, out.Endpoint = accepted, endpoint
	out.Owner = policyParkOwner{
		PrincipalID: principal, Endpoint: endpoint, OperationID: a.OperationID, CommandID: a.CommandID, TraceID: a.TraceID,
		ConversationID: a.ConversationID, HeadID: a.HeadID, Generation: a.Generation, StandingAgentID: a.StandingAgentID,
		MessageID: a.MessageID, MessageGeneration: a.MessageGeneration, ConfigRevision: a.ConfigRevision,
		SelectedBinding: accepted.SelectedBinding, SelectedRouteModel: accepted.SelectedRouteModel,
	}
	return out, nil
}

func policyParkMalformed(cause string, err error) error {
	if err != nil {
		return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
			Presentation: seam.PresentationUserAction, Message: "The retained policy park source is malformed.",
			UnderlyingCause: seam.UnderlyingCause{Source: "conversation.policy_park", Type: cause}}
	}
	return journalError(seam.CodeProtocolUnqualified, cause, "The retained policy park source is malformed.")
}
