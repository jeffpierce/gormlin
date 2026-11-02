package seam

// GoalEfficiencyState is the closed set of states an efficiency metric or a
// whole assessment reports.
type GoalEfficiencyState string

const (
	GoalEfficiencyEligible     GoalEfficiencyState = "eligible"
	GoalEfficiencyIncomplete   GoalEfficiencyState = "incomplete"
	GoalEfficiencyUnavailable  GoalEfficiencyState = "unavailable"
	GoalEfficiencyIncomparable GoalEfficiencyState = "incomparable"
	GoalEfficiencyUnconfigured GoalEfficiencyState = "unconfigured"
)

// The efficiency requests carry the conversation scope beside one command.
// The route checks that the conversation belongs to the goal before acting.

type GoalEfficiencyRubricRequest struct {
	ConversationID  OpaqueID                    `json:"conversation_id"`
	StandingAgentID OpaqueID                    `json:"standing_agent_id"`
	Command         GoalEfficiencyRubricCommand `json:"command"`
}

type GoalEfficiencyAcceptanceRequest struct {
	ConversationID  OpaqueID                        `json:"conversation_id"`
	StandingAgentID OpaqueID                        `json:"standing_agent_id"`
	Command         GoalEfficiencyAcceptanceCommand `json:"command"`
}

type GoalEfficiencyAssessRequest struct {
	ConversationID  OpaqueID                    `json:"conversation_id"`
	StandingAgentID OpaqueID                    `json:"standing_agent_id"`
	Command         GoalEfficiencyAssessCommand `json:"command"`
}
