package goals

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// isLifecycleControl is pause, stop or resume: the operator's controls over a goal.
func isLifecycleControl(a seam.GoalAction) bool {
	return a == seam.GoalPause || a == seam.GoalStop || a == seam.GoalResume
}

// ValidateControl checks a pause, stop or resume that needs nothing from the goal file (its shape and
// the caller's identity), so a caller that acts before saving can refuse a malformed command first.
func ValidateControl(c seam.GoalCommand, caller seam.GoalCommandContext) error {
	if err := validateCommand(c, caller); err != nil {
		return err
	}
	return validatePayload(c)
}

// authorizeLifecycle decides who may pause, stop or resume this goal (project lead, gormlin:157).
// The operator may always. An agent may pause or stop its own goal, and resume a pause that it or
// another turn of itself made. It may resume a pause the operator made, or a blocked or budget-exhausted
// goal, only when the current turn carries the operator's own request. A goal belonging to another
// agent is never the caller's to control. A stopped goal stays final (applyState refuses its resume).
func authorizeLifecycle(g *goal, c seam.GoalCommand, caller seam.GoalCommandContext) error {
	if !isLifecycleControl(c.Action) {
		return nil
	}
	if caller.PrincipalID == "" || g.body.PrincipalID != caller.PrincipalID {
		return refuse(seam.CodeJobMissing, "goals: goal %s does not exist", g.id())
	}
	if caller.Actor == seam.GoalActorOperator {
		return nil
	}
	if g.body.StandingAgentID != caller.StandingAgentID {
		return refuse(seam.CodeJobInvalid, "goals: this goal belongs to another agent; only its own agent or the operator may %s it", c.Action)
	}
	if c.Action != seam.GoalResume || caller.DirectHumanRequest {
		return nil
	}
	if g.body.State == seam.GoalStopped {
		return nil // applyState gives the final answer for a stopped goal
	}
	if g.body.State != seam.GoalPaused {
		return refuse(seam.CodeJobInvalid, "goals: resuming a %s goal needs the operator's request in the current message", g.body.State)
	}
	// A pause the agent made on the operator's request in that turn is the operator's pause.
	if by := pausedBy(g); by == nil || by.Actor != seam.GoalActorPrimaryAgent || by.SourceHumanMessage != "" {
		return refuse(seam.CodeJobInvalid, "goals: the operator paused this goal; resume it only when the operator asks you to in the current message")
	}
	return nil
}

// RefuseOtherAgentStop is the refusal for an agent stopping a goal of another agent; the runtime
// uses it when it learns the owner before the save (goalruntime/stop_first.go).
func RefuseOtherAgentStop() error {
	return refuse(seam.CodeJobInvalid, "goals: this goal belongs to another agent; only its own agent or the operator may stop it")
}

// pausedBy is the receipt of the pause that put a paused goal in that state.
func pausedBy(g *goal) *seam.GoalReceipt {
	for i := len(g.body.Receipts) - 1; i >= 0; i-- {
		if g.body.Receipts[i].Action == seam.GoalPause {
			return &g.body.Receipts[i]
		}
	}
	return nil
}
