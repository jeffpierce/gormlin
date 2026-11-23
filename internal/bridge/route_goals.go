package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaGoalsRead  = seam.SchemaGoalsRead
	SchemaGoalsApply = seam.SchemaGoalsApply
)

func init() {
	schemaTable[KindQuery][SchemaGoalsRead] = struct{}{}
	schemaTable[KindCommand][SchemaGoalsApply] = struct{}{}
	schemaTable[KindReply][SchemaGoalsRead] = struct{}{}
	schemaTable[KindReply][SchemaGoalsApply] = struct{}{}
}

func (r *Router) routeGoals(env Envelope, deps Deps, log *slog.Logger) {
	if deps.GoalAuthority == nil || deps.Endpoint == nil || deps.Conversations == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Persistent goals are unavailable on this host.", log)
		return
	}
	var req seam.GoalsRequest
	d := json.NewDecoder(bytes.NewReader(env.Payload))
	d.DisallowUnknownFields()
	if len(env.Payload) > 64<<10 || d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF || req.ConversationID == "" || req.StandingAgentID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed goal request or missing conversation identity.", log)
		return
	}
	endpoint := *deps.Endpoint
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	var logged seam.GoalCommand
	if req.Command != nil {
		logged = *req.Command
	}
	submit := deps.Lanes.SubmitRequest
	if env.SchemaVersion == SchemaGoalsRead {
		// A goal read waits on the goal store's lock (seconds, right after a restart); beside
		// the drainer it cannot hold up the open chat's hydrate. It reads through the store's
		// own lock and conversation reads that are already concurrent. Commands keep their lane.
		submit = deps.Lanes.SubmitRecoveryRequest
	}
	ok, rejection := submit(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		target, err := goalTargetForConversation(ctx, deps.Conversations, endpoint, req.ConversationID, req.StandingAgentID)
		if err != nil {
			if req.Command != nil {
				logGoalCommandRefused(log, logged, "conversation_target", goalCommandCause(err, "The selected conversation is not available for this goal."), err)
			}
			r.replyTypedError(env, err, seam.CodeConversationMissing, err.Error(), log)
			return
		}
		if env.SchemaVersion == SchemaGoalsRead {
			if req.Command != nil {
				r.replyError(env, seam.CodeProtocolUnqualified, "Goal reads do not accept a command.", log)
				return
			}
			limit := req.Limit
			if limit == 0 {
				limit = 50
			}
			if limit < 1 || limit > 50 {
				r.replyError(env, seam.CodeProtocolUnqualified, "Goal page size must be 1..50.", log)
				return
			}
			query := seam.GoalReadQuery{GoalID: req.GoalID, PrincipalID: endpoint.PrincipalID,
				StandingAgentID: req.StandingAgentID, Limit: limit, Cursor: req.Cursor, Projection: req.Projection, History: req.History,
				ExcludeCompleted: req.ExcludeCompleted}
			if req.ThisConversation {
				query.ConversationID = req.ConversationID
			}
			out, err := deps.GoalAuthority.ReadGoal(ctx, query)
			if err != nil {
				r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Goals could not be read.", log)
				return
			}
			kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, out)
			r.post(kind, payload, env.CorrelationID)
			return
		}
		if req.Command == nil {
			r.replyError(env, seam.CodeProtocolUnqualified, "A goal command is required.", log)
			return
		}
		command := *req.Command
		if command.Action == seam.GoalCreate {
			if command.Spec == nil {
				r.replyError(env, seam.CodeProtocolUnqualified, "Creating a goal requires its specification.", log)
				return
			}
			command.Spec.Target = target
		} else {
			if command.GoalID == "" {
				r.replyError(env, seam.CodeProtocolUnqualified, "This goal action requires one goal identity.", log)
				return
			}
			current, readErr := deps.GoalAuthority.ReadGoal(ctx, seam.GoalReadQuery{GoalID: command.GoalID, PrincipalID: endpoint.PrincipalID, StandingAgentID: req.StandingAgentID, Limit: 1})
			if cause, stage := goalReadRefusal(current, readErr, req.StandingAgentID, req.ConversationID); cause != "" {
				logGoalCommandRefused(log, command, stage, cause, readErr)
				r.replyTypedError(env, readErr, seam.CodeRouteUnavailable, cause, log)
				return
			}
			if command.Spec != nil {
				command.Spec.Target = current.Goals[0].Target
			}
		}
		commandContext := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, SourceConversationID: req.ConversationID, DirectHumanRequest: true}
		logGoalCommandRequested(log, command, commandContext)
		out, err := deps.GoalAuthority.ApplyGoal(ctx, command, commandContext)
		if err != nil && out.ReceiptID == "" {
			cause := goalCommandCause(err, "The goal change could not be saved.")
			logGoalCommandRefused(log, command, "owner", cause, err)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, cause, log)
			return
		}
		if err != nil {
			log.Warn("goal command saved with follow-up failure", "module", "goals", "goal_id", out.GoalID, "receipt_id", out.ReceiptID, "command_id", out.CommandID,
				"action", command.Action, "stage", "follow_up", "cause", goalCommandCause(err, "The follow-up failed."))
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, seam.NewGoalCommandOutcome(out, err))
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		if req.Command != nil {
			logGoalCommandRefused(log, logged, "lane_admission", "The host is busy and did not accept the goal command; try again.", nil)
		}
		r.replyRejection(env, rejection, log)
	}
}

func goalTargetForConversation(ctx context.Context, store seam.ConversationCatalogStore, endpoint seam.SurfaceEndpoint, conversationID, standingAgentID seam.OpaqueID) (seam.GoalTarget, error) {
	if reader, ok := store.(interface {
		ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
	}); ok {
		coordinate, err := reader.ReadConversationCoordinate(ctx, conversationID)
		if err != nil {
			return seam.GoalTarget{}, err
		}
		if coordinate.ConversationID != conversationID || coordinate.StandingAgentID != standingAgentID {
			return seam.GoalTarget{}, seam.TypedError{Code: seam.CodeConversationMissing, Message: "The selected conversation is not available for this goal."}
		}
		return newGoalTarget(endpoint.PrincipalID, standingAgentID, coordinate), nil
	}

	cursor := ""
	seen := map[string]struct{}{}
	for {
		page, err := store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 50, Cursor: cursor})
		if err != nil {
			return seam.GoalTarget{}, err
		}
		for _, entry := range page.Conversations {
			if entry.ConversationID == conversationID && entry.StandingAgentID == standingAgentID {
				coord := entry.ConversationCoordinate
				return newGoalTarget(endpoint.PrincipalID, standingAgentID, coord), nil
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		if _, exists := seen[*page.NextCursor]; exists {
			return seam.GoalTarget{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Conversation history returned a repeating cursor; refresh the conversation list."}
		}
		seen[*page.NextCursor] = struct{}{}
		cursor = *page.NextCursor
	}
	return seam.GoalTarget{}, seam.TypedError{Code: seam.CodeConversationMissing, Message: "The selected conversation is not available for this goal."}
}

func newGoalTarget(principalID, standingAgentID seam.OpaqueID, coordinate seam.ConversationCoordinate) seam.GoalTarget {
	return seam.GoalTarget{PrincipalID: principalID, StandingAgentID: standingAgentID, Original: coordinate,
		Current: coordinate, SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}
}

func goalTargetContains(target seam.GoalTarget, conversationID seam.OpaqueID) bool {
	if target.Original.ConversationID == conversationID || target.Current.ConversationID == conversationID {
		return true
	}
	for _, link := range target.SuccessorLinks {
		if link.Predecessor.ConversationID == conversationID || link.Successor.ConversationID == conversationID {
			return true
		}
	}
	return false
}
