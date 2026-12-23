package seam

import "context"

// TaskCompleteTool is the host-owned tool a Jobs worker calls to finish its task.
const TaskCompleteTool = "task_complete"

// CauseNotFinished is the cause of a Jobs attempt the host ended because its
// worker never called task_complete.
const CauseNotFinished = "not_finished"

// The limits that end a Jobs attempt without task_complete.
const (
	TaskEndedByMaxTurns   = "max_turns"
	TaskEndedByNoProgress = "no_progress"
	// TaskNoProgressTurns is how many turns in a row without a successful tool
	// call end an attempt.
	TaskNoProgressTurns = 3
)

// TaskTurn is what one captured turn was to its Jobs task. It is saved on the
// child result, so the turn count and the no-progress count are always read
// from the saved results.
type TaskTurn struct {
	// Open: the turn ended without task_complete and the task goes on.
	Open bool `json:"open,omitempty"`
	// Turn is this turn's number within the attempt, from 1. A turn the
	// operator started by typing in the worker's chat is not counted; it
	// carries the number of the task's turn before it.
	Turn     int `json:"turn,omitempty"`
	MaxTurns int `json:"max_turns,omitempty"`
	// Progress: at least one tool call of the turn succeeded.
	Progress bool `json:"progress,omitempty"`
	// EndedBy names the limit that ended the attempt (TaskEndedBy*).
	EndedBy string `json:"ended_by,omitempty"`
	// InterruptedBy names who ended this turn with a forceful steer. The task
	// stays open and the steer's text is the next turn's input.
	InterruptedBy string `json:"interrupted_by,omitempty"`
}

// TaskTurnFacts is what the conversation owner knows about a turn being captured.
type TaskTurnFacts struct {
	// ToolSucceeded: a tool call of the turn returned without an error.
	ToolSucceeded bool
	// FinishOnly: the turn's tool calls were only the one that finishes the task.
	FinishOnly bool
	// Stopped: a Stop was recorded for the child.
	Stopped bool
	// SteeredBy names who ended the turn with a forceful steer whose text
	// waits for the next turn; empty when no steer ended it.
	SteeredBy string
	// Earlier are the origin's saved results, oldest first.
	Earlier []ChildResultObservation
}

// TaskTurnOwner is the Jobs authority's side of a worker's turns.
type TaskTurnOwner interface {
	// JudgeTaskTurn decides what a captured turn was to its task and returns
	// the result as it is saved.
	JudgeTaskTurn(ctx context.Context, obs ChildResultObservation, facts TaskTurnFacts) (ChildResultObservation, error)
	// NextTaskTurn is how the next turn of the open task the origin works on
	// starts, or why none may start now.
	NextTaskTurn(ctx context.Context, origin OpaqueID) (NextTaskTurn, error)
}

// NextTaskTurn opens the next turn of an open Jobs task.
type NextTaskTurn struct {
	// Message is the host's message. Input that waits in the worker's
	// conversation takes its place.
	Message string
	// Answers: the message carries the answer to a task_hold of the last turn,
	// so it goes with the waiting input instead of giving way to it.
	Answers bool
	// Wait says why no turn may start now; it is empty when one may.
	Wait string
}
