// Package plan owns the Plan-mode proposal/decision. They are lines in the
// conversation's own transcript file (last line for a plan wins per tool
// call), so they render the same after a restart. An approved plan becomes a
// goal through the goal owner; the goal's steps are the conversation's todo
// list, so this package keeps no checklist of its own.
package plan

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bounds. Every one is reported to the caller when reached.
const (
	MaxPlanChars      = 20000 // plan proposal and the edited plan, in characters
	MaxReasonChars    = 2000  // rejection reason
	MaxObjectiveChars = 300
	// MaxPlansShown bounds the plan records one conversation read returns.
	MaxPlansShown = 20
)

const (
	StateProposed   = "proposed"
	StateApproved   = "approved"
	StateRejected   = "rejected"
	StateSuperseded = "superseded"
)

const (
	DecisionApprove = "approve"
	DecisionReject  = "reject"
)

// Facts is the conversation transcript's fact lines, as this package needs them.
type Facts interface {
	Append(ctx context.Context, conversationID, name string, value any) error
	// Read returns up to limit newest lines of a fact, oldest first; more is
	// true when older lines were left out.
	Read(ctx context.Context, conversationID, name string, limit int) (lines []json.RawMessage, more bool, err error)
}

// TierSetter changes one conversation's explicit permission tier. A nil tier
// clears the override so the default applies again.
type TierSetter interface {
	SetConversationTier(ctx context.Context, conversationID string, tier *string, configRevision uint64) error
}

// Record is one plan proposal as the card shows it; the wire shape lives in seam.
type Record = seam.PlanRecord

// planLine is the persisted shape. Accepted snapshots retain the entire plan
// so bounded reads never need an old proposal to recover unfinished effects.
type planLine struct {
	Approval   *seam.PlanApproval `json:"approval,omitempty"`
	ToolCallID string             `json:"tool_call_id"`
	State      string             `json:"state"`
	Plan       string             `json:"plan,omitempty"`
	EditedPlan string             `json:"edited_plan,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	At         string             `json:"at"`
	// Objective and Steps are the structure the agent declared with the plan.
	Objective string          `json:"objective,omitempty"`
	Steps     []seam.GoalStep `json:"steps,omitempty"`
	// The operator's accepted values when they differ from the proposal.
	EditedObjective string              `json:"edited_objective,omitempty"`
	EditedSteps     []seam.GoalStep     `json:"edited_steps,omitempty"`
	Replaced        []seam.ReplacedGoal `json:"replaced,omitempty"`
	GoalID          string              `json:"goal_id,omitempty"`
	GoalError       string              `json:"goal_error,omitempty"`
}

// returnLine remembers the explicit tier the conversation had before Plan.
// An empty Tier means there was none (the conversation followed the default).
type returnLine struct {
	Tier string `json:"tier"`
}

// State is everything one conversation read returns to the operator surface;
// the wire shape lives in seam.
type State = seam.ConversationPlanState
