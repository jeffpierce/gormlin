package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// isGoalControl is a goal command that takes control of running work: pause, stop, resume.
func isGoalControl(a seam.GoalAction) bool {
	return a == seam.GoalPause || a == seam.GoalStop || a == seam.GoalResume
}

// runGoalControl is a pause, stop or resume from the operator. It runs on the control lane with
// nothing before the goal owner: no conversation lookup, no read of the goal, no revision check. The
// goal id names the goal and the command applies to its latest state (gormlin:152). A goal id the
// owner does not know is answered by the owner.
func (r *Router) runGoalControl(ctx context.Context, env Envelope, deps Deps, log *slog.Logger, endpoint seam.SurfaceEndpoint, req seam.GoalsRequest) {
	command := *req.Command
	if command.GoalID == "" {
		logGoalCommandRefused(log, command, "request", "This goal action requires one goal identity.", nil)
		r.replyError(env, seam.CodeProtocolUnqualified, "This goal action requires one goal identity.", log)
		return
	}
	r.applyGoalCommand(ctx, env, deps, log, endpoint, req, command)
}

// applyGoalCommand hands the command to the goal owner as the operator's own and answers the page with
// what the owner did. A saved Resume can succeed while work is already running or waiting.
// A failed or blocked follow-up comes with the saved receipt and the cause.
func (r *Router) applyGoalCommand(ctx context.Context, env Envelope, deps Deps, log *slog.Logger, endpoint seam.SurfaceEndpoint, req seam.GoalsRequest, command seam.GoalCommand) {
	started := time.Now()
	commandContext := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, SourceConversationID: req.ConversationID, DirectHumanRequest: true}
	if deps.ChatOnly {
		log.Info("startup goal control routed", "module", "goals", "receipt", true, "goal_id", command.GoalID,
			"command_id", command.CommandID, "action", command.Action, "principal_id", endpoint.PrincipalID,
			"endpoint_id", endpoint.EndpointID, "cause", "retained_goal_control")
	}
	logGoalCommandRequested(log, command, commandContext)
	out, err := deps.GoalAuthority.ApplyGoal(ctx, command, commandContext)
	if err != nil && out.ReceiptID == "" {
		cause := goalCommandCause(err, "The goal change could not be saved.")
		if command.Action == seam.GoalMove {
			cause = goalMoveCause(err)
		}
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
	log.Info("goal command answered", "module", "goals", "receipt", true, "goal_id", out.GoalID, "command_id", out.CommandID, "action", command.Action,
		"receipt_id", out.ReceiptID, "state", out.State, "follow_up_failed", err != nil, "elapsed_ms", time.Since(started).Milliseconds())
}
