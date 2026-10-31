package plan

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// DecideInput is the operator's decision on one proposed plan. ConfigRevision
// is set only when the conversation is in the Plan tier now: Approve then moves
// it out under that exact configuration revision.
type DecideInput struct {
	ConversationID string  `json:"conversation_id"`
	ToolCallID     string  `json:"tool_call_id"`
	Decision       string  `json:"decision"`
	EditedPlan     string  `json:"edited_plan,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	ConfigRevision *uint64 `json:"config_revision"`
}

// Decided is the settled record and the message the agent receives.
type Decided struct {
	Record  Record `json:"record"`
	Message string `json:"message"`
}

// Decide settles one proposed plan. On Approve with a ConfigRevision the tier
// moves first, so a refused tier change leaves the proposal open.
func (s *Service) Decide(ctx context.Context, in DecideInput, tiers TierSetter) (Decided, error) {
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
	} else if edited := strings.TrimSpace(in.EditedPlan); edited != "" && edited != rec.Plan {
		if line.EditedPlan, err = validText("edited plan", edited, MaxPlanChars); err != nil {
			return Decided{}, err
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
			s.log.Warn("plan approval could not move the tier", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "cause", err.Error())
			return Decided{}, fmt.Errorf("could not move this conversation out of Plan: %w", err)
		}
		if err := s.facts.Append(ctx, in.ConversationID, "plan_return", returnLine{}); err != nil {
			return Decided{}, err
		}
	}
	if err := s.facts.Append(ctx, in.ConversationID, "plan", line); err != nil {
		return Decided{}, err
	}
	rec.State, rec.At, rec.EditedPlan, rec.Reason = line.State, line.At, line.EditedPlan, line.Reason
	s.log.Info("plan decided", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID,
		"state", line.State, "edited", line.EditedPlan != "", "tier_moved", line.State == StateApproved && in.ConfigRevision != nil)
	return Decided{Record: *rec, Message: agentMessage(*rec)}, nil
}

func agentMessage(r Record) string {
	if r.State == StateRejected {
		return "Plan rejected by the operator. Reason: " + r.Reason +
			"\n\nStay in Plan mode: revise the plan and call the plan tool again, or ask the operator what they want."
	}
	if r.EditedPlan != "" {
		return "Plan approved by the operator, with their edits. Follow this edited plan and proceed:\n\n" + r.EditedPlan
	}
	return "Plan approved by the operator. Proceed with the plan you proposed."
}
