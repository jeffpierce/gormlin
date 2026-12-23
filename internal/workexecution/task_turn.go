package workexecution

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nextTaskTurn asks the Jobs authority whether the origin's open task may start its next turn now. It returns the
// host's message for that turn; input already waiting in the worker's conversation takes its place when the turn is
// planned (conversation.PrepareWorkExecutionPlan). A task that must wait (a hold, a goal that is not active, a cancel)
// keeps its enrollment and is asked again when that changes.
func (e *Executor) nextTaskTurn(ctx context.Context, origin seam.OpaqueID, snapshot seam.WorkExecutionSnapshot) (hostInput string, goesOn bool, err error) {
	if snapshot.OpenTurn == nil || snapshot.Active || e.taskTurns == nil {
		return "", false, nil
	}
	message, wait, err := e.taskTurns.NextTaskTurn(ctx, origin)
	if err != nil {
		return "", false, err
	}
	if wait != "" {
		e.log.Debug("jobs task turn waits", "work_origin_id", safeID(origin), "ended_turn", snapshot.OpenTurn.Turn, "cause", wait,
			"effect", "no turn is started; the task is asked again when the cause changes")
		return "", false, nil
	}
	e.log.Info("jobs task goes on", "receipt", true, "work_origin_id", safeID(origin), "conversation_id", safeID(snapshot.CurrentTarget.ConversationID),
		"ended_turn", snapshot.OpenTurn.Turn, "max_turns", snapshot.OpenTurn.MaxTurns, "cause", "turn_ended_without_task_complete",
		"effect", "the next turn starts in the same conversation with what waits there, else with the host's message")
	return message, true, nil
}
