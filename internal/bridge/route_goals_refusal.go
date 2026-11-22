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

// goalReadRefusal checks the goal a command names before the owner is asked. It
// returns the operator's cause and the stage that refused, or empty when the
// goal is the one the operator is looking at.
func goalReadRefusal(current seam.GoalReadReply, readErr error, standingAgentID, conversationID seam.OpaqueID) (cause, stage string) {
	switch {
	case readErr != nil:
		return "The goal could not be read: " + goalCommandCause(readErr, "the goal store did not answer."), "goal_read"
	case len(current.Goals) != 1:
		return "This goal no longer exists for this agent.", "goal_missing"
	case current.Goals[0].Target.StandingAgentID != standingAgentID || !goalTargetContains(current.Goals[0].Target, conversationID):
		return "This goal belongs to a different conversation or agent than the one you are viewing; reload the Goals panel.", "goal_target_mismatch"
	}
	return "", ""
}

func typedErrorName(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code)
	}
	return "untyped"
}
