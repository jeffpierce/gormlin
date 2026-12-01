package bridge

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaGoalEfficiencyRubric     = seam.SchemaGoalEfficiencyRubric
	SchemaGoalEfficiencyAcceptance = seam.SchemaGoalEfficiencyAcceptance
	SchemaGoalEfficiencyAssess     = seam.SchemaGoalEfficiencyAssess
	SchemaGoalEfficiencyHistory    = seam.SchemaGoalEfficiencyHistory
)

func init() {
	schemaTable[KindCommand][SchemaGoalEfficiencyRubric] = struct{}{}
	schemaTable[KindCommand][SchemaGoalEfficiencyAcceptance] = struct{}{}
	schemaTable[KindCommand][SchemaGoalEfficiencyAssess] = struct{}{}
	schemaTable[KindQuery][SchemaGoalEfficiencyHistory] = struct{}{}
	for _, schema := range []string{SchemaGoalEfficiencyRubric, SchemaGoalEfficiencyAcceptance, SchemaGoalEfficiencyAssess, SchemaGoalEfficiencyHistory} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeGoalEfficiency(env Envelope, deps Deps, log *slog.Logger) {
	if deps.GoalEfficiency == nil || deps.Endpoint == nil || deps.Lanes == nil || deps.Conversations == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Goal efficiency comparisons are unavailable on this host.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejected := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var body any
		var err error
		acceptanceOwnerCall := false
		principal := deps.Endpoint.PrincipalID
		switch env.SchemaVersion {
		case SchemaGoalEfficiencyRubric:
			var req seam.GoalEfficiencyRubricRequest
			if err = continuityDecode(env, &req); err == nil {
				_, err = goalTargetForConversation(ctx, deps.Conversations, *deps.Endpoint, req.ConversationID, req.StandingAgentID, log)
			}
			if err == nil {
				body, err = deps.GoalEfficiency.RecordRubricVersion(ctx, req.Command, seam.GoalEfficiencyOperatorContext{PrincipalID: principal, Actor: seam.GoalActorOperator, SourceConversationID: req.ConversationID})
			}
		case SchemaGoalEfficiencyAcceptance:
			var req seam.GoalEfficiencyAcceptanceRequest
			var target seam.GoalTarget
			if err = continuityDecode(env, &req); err == nil {
				target, err = goalTargetForConversation(ctx, deps.Conversations, *deps.Endpoint, req.ConversationID, req.StandingAgentID, log)
			}
			if err == nil && deps.GoalAuthority != nil {
				var reply seam.GoalReadReply
				reply, err = deps.GoalAuthority.ReadGoal(ctx, seam.GoalReadQuery{GoalID: req.Command.GoalID, PrincipalID: principal, StandingAgentID: req.StandingAgentID, Limit: 1})
				if err == nil && len(reply.Goals) == 0 {
					if retained, ok := deps.GoalAuthority.(interface {
						ReadRetainedEfficiencyGoal(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalView, error)
					}); ok {
						var goal seam.GoalView
						goal, err = retained.ReadRetainedEfficiencyGoal(ctx, principal, req.Command.GoalID)
						if err == nil {
							reply.Goals = []seam.GoalView{goal}
						}
					}
				}
				if err == nil && (len(reply.Goals) != 1 || !goalTargetContains(reply.Goals[0].Target, req.ConversationID) || reply.Goals[0].Target.StandingAgentID != req.StandingAgentID || target.StandingAgentID != req.StandingAgentID) {
					err = seam.TypedError{Code: seam.CodeConversationMissing, Message: "The selected conversation is not part of this goal."}
				}
			}
			if err == nil && deps.GoalAuthority == nil {
				err = seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Goal authority is unavailable."}
			}
			if err == nil {
				acceptanceOwnerCall = true
				body, err = deps.GoalEfficiency.RecordAcceptance(ctx, req.Command, seam.GoalEfficiencyOperatorContext{PrincipalID: principal, Actor: seam.GoalActorOperator, SourceConversationID: req.ConversationID})
			}
		case SchemaGoalEfficiencyAssess:
			var req seam.GoalEfficiencyAssessRequest
			if err = continuityDecode(env, &req); err == nil {
				_, err = goalTargetForConversation(ctx, deps.Conversations, *deps.Endpoint, req.ConversationID, req.StandingAgentID, log)
			}
			if err == nil {
				err = ensureEfficiencyConversation(ctx, deps, principal, req.StandingAgentID, req.ConversationID, req.Command.AcceptanceID, log)
			}
			if err == nil {
				body, err = deps.GoalEfficiency.Assess(ctx, req.Command, seam.GoalEfficiencyOperatorContext{PrincipalID: principal, Actor: seam.GoalActorOperator, SourceConversationID: req.ConversationID})
			}
		case SchemaGoalEfficiencyHistory:
			var req seam.GoalEfficiencyHistoryQuery
			if err = continuityDecode(env, &req); err == nil {
				req.PrincipalID = principal
				body, err = deps.GoalEfficiency.ReadHistory(ctx, req)
			}
		default:
			err = seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Unknown goal efficiency operation."}
		}
		if err != nil {
			message := "The goal efficiency operation could not be completed."
			// These acceptance refusals are explicitly constructed from safe
			// structural identities, not from supplied summaries or evidence.
			var typed seam.TypedError
			if acceptanceOwnerCall && errors.As(err, &typed) &&
				(typed.Code == seam.CodeJobInvalid || typed.Code == seam.CodeJobConflict) && typed.Message != "" {
				message = typed.Message
			}
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, message, log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejected, log)
	}
}

func ensureEfficiencyConversation(ctx context.Context, deps Deps, principal, standing, conversation, acceptanceID seam.OpaqueID, log *slog.Logger) error {
	if deps.GoalAuthority == nil {
		return seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Goal authority is unavailable."}
	}
	cursor := ""
	seen := map[string]struct{}{}
	var accepted *seam.GoalEfficiencyAcceptanceEvent
	for {
		page, err := deps.GoalEfficiency.ReadHistory(ctx, seam.GoalEfficiencyHistoryQuery{SchemaVersion: seam.SchemaGoalEfficiencyHistory, PrincipalID: principal, StandingAgentID: standing, Limit: 100, Cursor: cursor})
		if err != nil {
			return err
		}
		for i := range page.Acceptances {
			if page.Acceptances[i].AcceptanceID == acceptanceID && page.Acceptances[i].Action == seam.GoalEfficiencyAccept {
				accepted = &page.Acceptances[i]
				break
			}
		}
		if accepted != nil || page.NextCursor == "" {
			break
		}
		if _, ok := seen[page.NextCursor]; ok {
			log.Info("goal efficiency scan stopped on repeating cursor", "module", "bridge", "receipt", true, "cause", "repeating_cursor", "conversation_id", conversation)
			break
		}
		seen[page.NextCursor] = struct{}{}
		cursor = page.NextCursor
	}
	if accepted == nil {
		return seam.TypedError{Code: seam.CodeConversationMissing, Message: "The accepted completion is not available for this operator."}
	}
	page, err := deps.GoalAuthority.ReadGoal(ctx, seam.GoalReadQuery{GoalID: accepted.GoalID, PrincipalID: principal, StandingAgentID: standing, Limit: 1})
	if err != nil {
		return err
	}
	if len(page.Goals) != 1 || !goalTargetContains(page.Goals[0].Target, conversation) || page.Goals[0].Target.StandingAgentID != standing {
		return seam.TypedError{Code: seam.CodeConversationMissing, Message: "The selected conversation is not part of this accepted goal."}
	}
	return nil
}
