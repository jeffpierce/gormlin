package seam

// Schema names and wire shapes for Plan mode: the proposal card and the
// conversation todo list (internal/plan owns the behavior).
const (
	SchemaPlanState  = "gormlin.plan.state.v1"
	SchemaPlanDecide = "gormlin.plan.decide.v1"
)

// PlanRecordState is the closed set of states one plan proposal moves through.
type PlanRecordState string

const (
	PlanProposed   PlanRecordState = "proposed"
	PlanApproved   PlanRecordState = "approved"
	PlanRejected   PlanRecordState = "rejected"
	PlanSuperseded PlanRecordState = "superseded"
)

// PlanTodoStatus is the closed set of todo item statuses.
type PlanTodoStatus string

const (
	PlanTodoPending    PlanTodoStatus = "pending"
	PlanTodoInProgress PlanTodoStatus = "in_progress"
	PlanTodoDone       PlanTodoStatus = "done"
)

// PlanDecisionKind is the operator's ruling on a proposed plan.
type PlanDecisionKind string

const (
	PlanDecisionApprove PlanDecisionKind = "approve"
	PlanDecisionReject  PlanDecisionKind = "reject"
)

// PlanStateRequest asks for one conversation's plans and todo list.
type PlanStateRequest struct {
	ConversationID string `json:"conversation_id"`
}

// PlanRecord is one plan proposal as the card shows it: the folded lines for
// one tool call.
type PlanRecord struct {
	ToolCallID string          `json:"tool_call_id"`
	State      PlanRecordState `json:"state"`
	Plan       string          `json:"plan"`
	EditedPlan string          `json:"edited_plan,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	At         string          `json:"at"`
}

// TodoItem is one line of the conversation todo list.
type TodoItem struct {
	Text   string         `json:"text"`
	Status PlanTodoStatus `json:"status"`
}

// ConversationPlanState is everything one conversation read returns to the
// operator surface.
type ConversationPlanState struct {
	Plans          []PlanRecord `json:"plans"`
	PlansTruncated bool         `json:"plans_truncated,omitempty"`
	Todo           []TodoItem   `json:"todo"`
	TodoAt         string       `json:"todo_at,omitempty"`
	// ReturnTier is the explicit tier Approve restores; empty means clear the
	// conversation override so the default tier applies.
	ReturnTier string `json:"return_tier"`
}

// PlanDecision is the operator's decision on one proposed plan. ConfigRevision
// is set only when the conversation is in the Plan tier now: Approve then moves
// it out under that exact configuration revision.
type PlanDecision struct {
	ConversationID string           `json:"conversation_id"`
	ToolCallID     string           `json:"tool_call_id"`
	Decision       PlanDecisionKind `json:"decision"`
	EditedPlan     string           `json:"edited_plan,omitempty"`
	Reason         string           `json:"reason,omitempty"`
	ConfigRevision *uint64          `json:"config_revision"`
}

// PlanDecided is the settled record and the message the agent receives.
type PlanDecided struct {
	Record  PlanRecord `json:"record"`
	Message string     `json:"message"`
}
