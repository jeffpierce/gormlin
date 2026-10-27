package conversation

import (
	"context"
	"database/sql"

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

func policyParkMalformed(cause string, err error) error {
	if err != nil {
		return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
			Presentation: seam.PresentationUserAction, Message: "The retained policy park source is malformed.",
			UnderlyingCause: seam.UnderlyingCause{Source: "conversation.policy_park", Type: cause}}
	}
	return journalError(seam.CodeProtocolUnqualified, cause, "The retained policy park source is malformed.")
}

// qualifyRetainedRequestDecision checks the count decision carried by a held
// attempt against that attempt's own scope and revision provenance.
func qualifyRetainedRequestDecision(view seam.UsageAttemptView) error {
	d := view.PolicyDecision
	if d == nil {
		// A time or money hold carries its own decision, qualified by the boundary.
		return nil
	}
	if d.AttemptID != view.Attribution.AttemptID || !qualifiedPolicyRevision(view, d.ConfigRevision, d.PolicyID, "count") ||
		d.CreatedAt.IsZero() || !d.CreatedAt.Equal(view.Attribution.AdmittedAt) ||
		(d.Rule != nil && !seam.UsageMatchesPolicyScope(view.Attribution, d.Rule.Scope)) {
		return policyParkMalformed("usage_request_decision_missing", nil)
	}
	return nil
}
