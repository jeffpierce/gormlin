package seam

// Schema names and wire shapes for Plan mode: the proposal card
// (internal/plan owns the behavior; the goal owns the step checklist).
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

// ReplacedGoal is an earlier goal that an approved plan stopped.
type ReplacedGoal struct {
	GoalID    string `json:"goal_id"`
	Objective string `json:"objective"`
}

// PlanDecisionKind is the operator's ruling on a proposed plan.
type PlanDecisionKind string

const (
	PlanDecisionApprove      PlanDecisionKind = "approve"
	PlanDecisionReject       PlanDecisionKind = "reject"
	PlanDecisionStopRecovery PlanDecisionKind = "stop_recovery"
)

// PlanStateRequest asks for one conversation's plans.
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
	// Objective and Steps are the structure the agent declared with the plan.
	Objective string     `json:"objective"`
	Steps     []GoalStep `json:"steps"`
	// EditedObjective and EditedSteps are the operator's accepted values when
	// they differ from the proposal.
	EditedObjective string     `json:"edited_objective,omitempty"`
	EditedSteps     []GoalStep `json:"edited_steps,omitempty"`
	// Approval is the accepted decision and unfinished effects, retained in the transcript.
	Approval *PlanApproval `json:"approval,omitempty"`
	// GoalID is the goal an approval created; GoalError is why it could not.
	GoalID string `json:"goal_id,omitempty"`
	// Replaced lists the earlier goals of the conversation this approval stopped.
	Replaced  []ReplacedGoal `json:"replaced,omitempty"`
	GoalError string         `json:"goal_error,omitempty"`
}

// ConversationPlanState is everything one conversation read returns to the
// operator surface.
type ConversationPlanState struct {
	Plans          []PlanRecord `json:"plans"`
	PlansTruncated bool         `json:"plans_truncated,omitempty"`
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
	// EditedObjective and EditedSteps are the accepted values the operator
	// changed in the approval UI; an empty value keeps the agent's.
	EditedObjective     string     `json:"edited_objective,omitempty"`
	EditedSteps         []GoalStep `json:"edited_steps,omitempty"`
	Reason              string     `json:"reason,omitempty"`
	RecreateMissingGoal bool       `json:"recreate_missing_goal,omitempty"`
	ConfigRevision      *uint64    `json:"config_revision"`
}

// PlanDecided is the settled record and the message the agent receives.
type PlanDecided struct {
	Record  PlanRecord `json:"record"`
	Message string     `json:"message"`
}

// PlanApproval is part of the accepted conversation plan, not an operation journal.
// Complete is written only after the tier and exact predecessor effects settle.
type PlanApproval struct {
	GoalID              string                 `json:"goal_id"`
	Target              ConversationCoordinate `json:"target"`
	SettledPredecessors []string               `json:"settled_predecessors,omitempty"`
	Predecessors        []ReplacedGoal         `json:"predecessors"`
	ConfigRevision      *uint64                `json:"config_revision,omitempty"`
	ReturnTier          string                 `json:"return_tier"`
	TierDone            bool                   `json:"tier_done"`
	MissingGoal         bool                   `json:"missing_goal,omitempty"`
	GoalAttempted       bool                   `json:"goal_attempted"`
	Abandoned           bool                   `json:"abandoned,omitempty"`
	Complete            bool                   `json:"complete"`
	Error               string                 `json:"error,omitempty"`
}
