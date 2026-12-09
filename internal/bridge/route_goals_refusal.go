package bridge

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalCommandCause is the plain sentence a refused goal command shows the
// operator: the owner's own refusal text without its package prefix, capital
// first letter, closed with a full stop. Without a cause it is the fallback.
func goalCommandCause(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	text := strings.TrimSpace(err.Error())
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Message != "" {
		text = typed.Message
	}
	text = strings.TrimSpace(strings.TrimPrefix(text, "goals:"))
	if len(text) > 240 {
		text = text[:240] + "..."
	}
	if text == "" {
		return fallback
	}
	text = strings.ToUpper(text[:1]) + text[1:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// logGoalCommandRequested is the receipt that a person's goal command reached
// the host. Resume has its own message because a Resume that does nothing is the
// failure operators report.
func logGoalCommandRequested(log *slog.Logger, command seam.GoalCommand, caller seam.GoalCommandContext) {
	message := "goal command requested"
	if command.Action == seam.GoalResume {
		message = "goal resume requested"
	}
	log.Info(message, "receipt", true, "goal_id", command.GoalID, "goal_revision", command.GoalRevision, "command_id", command.CommandID,
		"action", command.Action, "actor", caller.Actor, "conversation_id", caller.SourceConversationID)
}

// logGoalCommandRefused says where on the route a goal command stopped and why.
// Every refusal is a warning with the goal, the command, the stage and the cause
// the operator was shown.
func logGoalCommandRefused(log *slog.Logger, command seam.GoalCommand, stage, cause string, err error) {
	message := "goal command refused"
	if command.Action == seam.GoalResume {
		message = "goal resume refused"
	}
	attrs := []any{"receipt", true, "goal_id", command.GoalID, "goal_revision", command.GoalRevision, "command_id", command.CommandID,
		"action", command.Action, "stage", stage, "cause", cause}
	if err != nil {
		attrs = append(attrs, "error", err.Error(), "error_type", typedErrorName(err))
	}
	log.Warn(message, attrs...)
}

// goalReadRefusal checks that a revise can find the goal it names: the revise copies the goal's own
// target, so a goal that cannot be read ends it. It returns the operator's cause and the stage, or
// empty when the goal was found. Pause, stop and resume do not read the goal at all.
func goalReadRefusal(current seam.GoalReadReply, readErr error) (cause, stage string) {
	switch {
	case readErr != nil:
		return "The goal could not be read: " + goalCommandCause(readErr, "the goal store did not answer."), "goal_read"
	case len(current.Goals) != 1:
		return "This goal no longer exists.", "goal_missing"
	}
	return "", ""
}

// logGoalViewedFromElsewhere notes, once and without refusing, that a goal command came from a
// conversation or agent outside the goal's own target chain (a stale Goals panel). The goal id names
// the goal and the command applies to it.
func logGoalViewedFromElsewhere(log *slog.Logger, command seam.GoalCommand, target seam.GoalTarget, standingAgentID, conversationID seam.OpaqueID) {
	if target.StandingAgentID == standingAgentID && goalTargetContains(target, conversationID) {
		return
	}
	log.Info("goal command from outside the goal's conversation", "module", "goals", "goal_id", command.GoalID, "command_id", command.CommandID, "action", command.Action,
		"request_conversation_id", conversationID, "request_standing_agent_id", standingAgentID, "goal_standing_agent_id", target.StandingAgentID,
		"goal_conversation_id", target.Current.ConversationID, "effect", "applied to the goal named by its id")
}

func typedErrorName(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code)
	}
	return "untyped"
}

func goalMoveCause(err error) string {
	switch typedCode(err, seam.CodeRouteUnavailable) {
	case seam.CodeGoalActiveExists:
		return "This chat already has an unfinished goal. Finish or stop it before moving another goal here."
	case seam.CodeConversationMissing:
		return "Open a chat for the same agent to move this goal."
	case seam.CodeJobMissing:
		return "This goal no longer exists."
	case seam.CodeJobInvalid:
		return goalCommandCause(err, "The move was refused.")
	default:
		return "The goal could not be moved. Try again."
	}
}
