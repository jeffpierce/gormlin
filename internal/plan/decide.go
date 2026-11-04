package plan

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DecideInput is the operator's decision on one proposed plan; the wire shape lives in seam.
type DecideInput = seam.PlanDecision

// Decided is the settled record and the message the agent receives.
type Decided = seam.PlanDecided

// GoalFromPlan is what the goal owner needs to create the one goal an approved
// plan makes.
type GoalFromPlan struct {
	ConversationID string
	ToolCallID     string
	Objective      string
	PlanText       string
	Steps          []seam.GoalStep
}

// GoalMaker creates a goal for the plan's conversation and its standing agent
// through the goal owner and returns the goal id. The create command id is
// derived from the plan tool call, so a repeat names the same command.
type GoalMaker interface {
	CreateGoal(ctx context.Context, in GoalFromPlan) (GoalCreated, error)
}

// GoalCreated is the new goal and the earlier goals of the conversation that
// it replaced (each stopped through the goal owner's stop command).
type GoalCreated struct {
	GoalID   string
	Replaced []seam.ReplacedGoal
}

// Decide settles one proposed plan. On Approve with a ConfigRevision the tier
// moves first, so a refused tier change leaves the proposal open. Approval
// (with or without edits) then creates exactly one goal from the accepted
// objective, steps and plan text; if the goal owner refuses, the plan stays
// approved and the record carries the cause (GoalError). Rejection creates
// nothing.
func (s *Service) Decide(ctx context.Context, in DecideInput, tiers TierSetter, goals GoalMaker) (Decided, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Decision != DecisionApprove && in.Decision != DecisionReject {
		return Decided{}, fmt.Errorf("decision must be %q or %q, got %q", DecisionApprove, DecisionReject, in.Decision)
	}
	records, _, err := s.folded(ctx, in.ConversationID)
	if err != nil {
		return Decided{}, err
	}
	var rec *Record
	for i := range records {
		if records[i].ToolCallID == in.ToolCallID {
			rec = &records[i]
		}
	}
	if rec == nil {
		return Decided{}, fmt.Errorf("no plan %s is retained for this conversation", in.ToolCallID)
	}
	if rec.State != StateProposed {
		return Decided{}, fmt.Errorf("this plan is already %s", rec.State)
	}
	line := planLine{ToolCallID: rec.ToolCallID, State: StateApproved, At: now()}
	if in.Decision == DecisionReject {
		reason, err := validText("rejection reason", in.Reason, MaxReasonChars)
		if err != nil {
			return Decided{}, err
		}
		line.State, line.Reason = StateRejected, reason
	} else {
		if edited := strings.TrimSpace(in.EditedPlan); edited != "" && edited != rec.Plan {
			if line.EditedPlan, err = validText("edited plan", edited, MaxPlanChars); err != nil {
				return Decided{}, err
			}
		}
		if edited := strings.TrimSpace(in.EditedObjective); edited != "" && edited != rec.Objective {
			if line.EditedObjective, err = validObjective(edited); err != nil {
				return Decided{}, err
			}
		}
		if len(in.EditedSteps) > 0 {
			steps, err := ValidSteps(in.EditedSteps, false)
			if err != nil {
				return Decided{}, err
			}
			if !sameSteps(steps, rec.Steps) {
				line.EditedSteps = steps
			}
		}
	}
	if line.State == StateApproved && in.ConfigRevision != nil {
		if tiers == nil {
			return Decided{}, errors.New("the conversation tier cannot be changed: no tier authority is attached")
		}
		ret, err := s.returnTier(ctx, in.ConversationID)
		if err != nil {
			return Decided{}, err
		}
		var tier *string
		if ret != "" {
			tier = &ret
		}
		if err := tiers.SetConversationTier(ctx, in.ConversationID, tier, *in.ConfigRevision); err != nil {
			s.log.Warn("plan approval could not move the tier", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "cause", err.Error(), "effect", "plan decision not applied; conversation stays in Plan")
			return Decided{}, fmt.Errorf("could not move this conversation out of Plan: %w", err)
		}
		if err := s.facts.Append(ctx, in.ConversationID, "plan_return", returnLine{}); err != nil {
			return Decided{}, err
		}
	}
	if line.State == StateApproved {
		s.makeGoal(ctx, in, rec, &line, goals)
	}
	if err := s.facts.Append(ctx, in.ConversationID, "plan", line); err != nil {
		return Decided{}, err
	}
	rec.State, rec.At, rec.EditedPlan, rec.Reason = seam.PlanRecordState(line.State), line.At, line.EditedPlan, line.Reason
	rec.EditedObjective, rec.EditedSteps, rec.GoalID, rec.GoalError = line.EditedObjective, line.EditedSteps, line.GoalID, line.GoalError
	rec.Replaced = line.Replaced
	s.log.Info("plan decided", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID,
		"state", line.State, "edited", line.EditedPlan != "", "edited_objective", line.EditedObjective != "", "edited_steps", line.EditedSteps != nil,
		"goal_id", line.GoalID, "tier_moved", line.State == StateApproved && in.ConfigRevision != nil)
	return Decided{Record: *rec, Message: agentMessage(*rec)}, nil
}

func (s *Service) makeGoal(ctx context.Context, in DecideInput, rec *Record, line *planLine, goals GoalMaker) {
	objective, steps, text := rec.Objective, rec.Steps, rec.Plan
	refused := false // the goal owner declined with a typed reason shown to the operator
	if line.EditedObjective != "" {
		objective = line.EditedObjective
	}
	if line.EditedSteps != nil {
		steps = line.EditedSteps
	}
	if line.EditedPlan != "" {
		text = line.EditedPlan
	}
	if goals == nil {
		line.GoalError = "no goal owner is attached"
	} else if created, err := goals.CreateGoal(ctx, GoalFromPlan{ConversationID: in.ConversationID, ToolCallID: in.ToolCallID,
		Objective: objective, PlanText: text, Steps: steps}); err != nil {
		// A created goal whose predecessor could not be stopped is still reported.
		line.GoalID, line.Replaced, line.GoalError = created.GoalID, created.Replaced, err.Error()
		var typed seam.TypedError
		refused = errors.As(err, &typed)
	} else {
		line.GoalID, line.Replaced = created.GoalID, created.Replaced
	}
	if line.GoalError != "" {
		if refused {
			s.log.Info("plan approved but its goal was not created", "receipt", true, "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "cause", line.GoalError)
			return
		}
		s.log.Warn("plan approved but its goal was not created", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "cause", line.GoalError, "effect", "approved plan has no goal")
		return
	}
	s.log.Info("plan decision created goal", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "decision", "approve",
		"goal_id", line.GoalID, "steps", len(steps), "edited", line.EditedPlan != "" || line.EditedObjective != "" || line.EditedSteps != nil)
}

func sameSteps(a, b []seam.GoalStep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func agentMessage(r Record) string {
	return planMessage(r) + goalNote(r)
}

func goalNote(r Record) string {
	if r.State != StateApproved {
		return ""
	}
	if r.GoalID != "" && r.GoalError != "" {
		return "\n\nGormlin created goal " + r.GoalID + " from this plan, but: " + r.GoalError + ". Tell the operator."
	}
	if r.GoalID == "" {
		return "\n\nNo goal could be created from this plan (" + r.GoalError + "); tell the operator."
	}
	steps := r.Steps
	if r.EditedSteps != nil {
		steps = r.EditedSteps
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n\nGormlin created goal %s from this plan. Its steps are the todo list:", r.GoalID)
	for i, st := range steps {
		fmt.Fprintf(&b, "\n%d. [%s] %s", i+1, st.Status, st.Text)
	}
	for _, old := range r.Replaced {
		fmt.Fprintf(&b, "\nThis approval replaced your earlier goal %s (%q): it was stopped, and the new goal is the conversation's only active goal.", old.GoalID, old.Objective)
	}
	b.WriteString("\nMark steps with jobs goal_progress (step_updates by position plus a summary); change the list with jobs goal_revise (steps). All steps done does not complete the goal: finish with jobs goal_complete and a result summary.")
	return b.String()
}

func planMessage(r Record) string {
	if r.State == StateRejected {
		return "Plan rejected by the operator. Reason: " + r.Reason +
			"\n\nStay in Plan mode: revise the plan and call the plan tool again, or ask the operator what they want."
	}
	if r.EditedPlan != "" {
		return "Plan approved by the operator, with their edits. Follow this edited plan and proceed:\n\n" + r.EditedPlan
	}
	return "Plan approved by the operator. Proceed with the plan you proposed."
}
