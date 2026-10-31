// Package plan owns the Plan-mode proposal/decision and the conversation todo
// list. Both are lines in the conversation's own transcript file (last line for
// a plan wins per tool call, last todo line wins for the list), so they render
// the same after a restart. Nothing here is kept outside the transcript.
package plan

import (
	"context"
	"encoding/json"
)

// Bounds. Every one is reported to the caller when reached.
const (
	MaxPlanChars     = 20000 // plan proposal and the edited plan, in characters
	MaxReasonChars   = 2000  // rejection reason
	MaxTodoItems     = 50
	MaxTodoItemChars = 200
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

const (
	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusDone       = "done"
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

// Record is one plan proposal as the card shows it: the folded lines for one
// tool call.
type Record struct {
	ToolCallID string `json:"tool_call_id"`
	State      string `json:"state"`
	Plan       string `json:"plan"`
	EditedPlan string `json:"edited_plan,omitempty"`
	Reason     string `json:"reason,omitempty"`
	At         string `json:"at"`
}

// planLine is the persisted shape: one line per state change of a tool call.
type planLine struct {
	ToolCallID string `json:"tool_call_id"`
	State      string `json:"state"`
	Plan       string `json:"plan,omitempty"`
	EditedPlan string `json:"edited_plan,omitempty"`
	Reason     string `json:"reason,omitempty"`
	At         string `json:"at"`
}

// returnLine remembers the explicit tier the conversation had before Plan.
// An empty Tier means there was none (the conversation followed the default).
type returnLine struct {
	Tier string `json:"tier"`
}

type TodoItem struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

type todoLine struct {
	Items []TodoItem `json:"items"`
	At    string     `json:"at"`
}

// State is everything one conversation read returns to the operator surface.
type State struct {
	Plans          []Record   `json:"plans"`
	PlansTruncated bool       `json:"plans_truncated,omitempty"`
	Todo           []TodoItem `json:"todo"`
	TodoAt         string     `json:"todo_at,omitempty"`
	// ReturnTier is the explicit tier Approve restores; empty means clear the
	// conversation override so the default tier applies.
	ReturnTier string `json:"return_tier"`
}
