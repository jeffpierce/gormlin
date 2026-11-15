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
	Approval       *seam.PlanApproval
	Recover        bool
	Replaced       []seam.ReplacedGoal
	Progress       func(GoalCreated) error
}

// GoalMaker creates a goal for the plan's conversation and its standing agent
// through the goal owner, bound to the accepted plan and reserved goal ID.
type GoalMaker interface {
	CreateGoal(ctx context.Context, in GoalFromPlan) (GoalCreated, error)
}

// GoalCreated is the new goal and the earlier goals of the conversation that
// it replaced (each stopped through the goal owner's stop command).
type GoalCreated struct {
	Missing  bool
	Settled  []string
	GoalID   string
	Replaced []seam.ReplacedGoal
}

// Decide saves acceptance before any external effect. Repeated approval resumes
// the saved decision and never substitutes edits or a fresh goal identity.
func (s *Service) Decide(ctx context.Context, in DecideInput, tiers TierSetter, goals GoalMaker) (Decided, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Decision != DecisionApprove && in.Decision != DecisionReject && in.Decision != seam.PlanDecisionStopRecovery {
		return Decided{}, fmt.Errorf("invalid plan decision")
	}
	// An earlier complete append may still be sync-uncertain in this process.
	if confirmer, ok := s.facts.(interface {
		Confirm(context.Context, string) error
	}); ok {
		if err := confirmer.Confirm(ctx, in.ConversationID); err != nil {
			return Decided{}, fmt.Errorf("cannot confirm retained plan facts before decision: %w", err)
		}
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
		return Decided{}, fmt.Errorf("plan %s is not retained in this conversation", in.ToolCallID)
	}
	if rec.Approval != nil && !rec.Approval.Complete && !rec.Approval.Abandoned {
		if in.Decision == seam.PlanDecisionStopRecovery {
			rec.Approval.Abandoned = true
			rec.At = now()
			if err := s.saveRecord(ctx, in.ConversationID, *rec); err != nil {
				return Decided{}, err
			}
			s.log.Info("plan approval recovery stopped by operator", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "goal_id", rec.GoalID, "tier_done", rec.Approval.TierDone)
			return Decided{Record: *rec}, nil
		}
		if in.Decision != DecisionApprove || in.EditedPlan != "" || in.EditedObjective != "" || len(in.EditedSteps) > 0 {
			return Decided{}, fmt.Errorf("resume the already accepted plan without changing its decision")
		}
		if in.RecreateMissingGoal && !rec.Approval.MissingGoal {
			return Decided{}, fmt.Errorf("the accepted plan does not have a confirmed missing goal")
		}
		return s.resumeApproval(ctx, in, rec, tiers, goals)
	}
	if rec.State == StateApproved && rec.Approval != nil && rec.Approval.Complete && in.Decision == DecisionApprove && in.EditedPlan == "" && in.EditedObjective == "" && len(in.EditedSteps) == 0 {
		return Decided{Record: *rec, Message: agentMessage(*rec)}, nil
	}
	if rec.State != StateProposed {
		return Decided{}, fmt.Errorf("this plan is already %s", rec.State)
	}
	if in.Decision == seam.PlanDecisionStopRecovery {
		return Decided{}, fmt.Errorf("this plan has no unfinished approval recovery")
	}
	rec.At = now()
	if in.Decision == DecisionReject {
		rec.Reason, err = validText("rejection reason", in.Reason, MaxReasonChars)
		if err != nil {
			return Decided{}, err
		}
		rec.State = StateRejected
		if err = s.saveRecord(ctx, in.ConversationID, *rec); err != nil {
			return Decided{}, err
		}
		return Decided{Record: *rec, Message: agentMessage(*rec)}, nil
	}
	if edited := strings.TrimSpace(in.EditedPlan); edited != "" {
		rec.EditedPlan, err = validText("edited plan", edited, MaxPlanChars)
		if err != nil {
			return Decided{}, err
		}
	}
	if edited := strings.TrimSpace(in.EditedObjective); edited != "" {
		rec.EditedObjective, err = validObjective(edited)
		if err != nil {
			return Decided{}, err
		}
	}
	if len(in.EditedSteps) > 0 {
		rec.EditedSteps, err = ValidSteps(in.EditedSteps, false)
		if err != nil {
			return Decided{}, err
		}
	}
	approval := &seam.PlanApproval{GoalID: string(seam.NewOpaqueID()), ConfigRevision: in.ConfigRevision, TierDone: in.ConfigRevision == nil}
	if in.ConfigRevision != nil {
		if tiers == nil {
			return Decided{}, errors.New("no conversation tier authority is attached")
		}
		approval.ReturnTier, err = s.returnTier(ctx, in.ConversationID)
		if err != nil {
			return Decided{}, err
		}
	}
	if preparer, ok := goals.(interface {
		PrepareGoal(context.Context, string) (seam.ConversationCoordinate, []seam.ReplacedGoal, error)
	}); ok {
		approval.Target, approval.Predecessors, err = preparer.PrepareGoal(ctx, in.ConversationID)
		if err != nil {
			return Decided{}, err
		}
	}
	rec.State, rec.Approval = StateApproved, approval
	if err = s.saveRecord(ctx, in.ConversationID, *rec); err != nil {
		return Decided{}, fmt.Errorf("could not establish durable plan acceptance; no tier or goal effects started: %w", err)
	}
	return s.resumeApproval(ctx, in, rec, tiers, goals)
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
		fmt.Fprintf(&b, "\nThis approval replaced your earlier goal %s (%q): it was stopped.", old.GoalID, old.Objective)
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
