package seam

// GoalsRequest is the page's goal read or apply request. A read carries the
// conversation scope, an optional page size and cursor, and optionally one
// goal, a projection or a history query; an apply carries the scope and one
// Command. The route rejects a read with a Command and an apply without one.
type GoalsRequest struct {
	ConversationID  OpaqueID              `json:"conversation_id"`
	StandingAgentID OpaqueID              `json:"standing_agent_id"`
	GoalID          OpaqueID              `json:"goal_id,omitempty"`
	Cursor          string                `json:"cursor,omitempty"`
	Limit           int                   `json:"limit,omitempty"`
	Command         *GoalCommand          `json:"command,omitempty"`
	Projection      GoalReadProjection    `json:"projection,omitempty"`
	History         *GoalHistoryReadQuery `json:"history,omitempty"`
	// ThisConversation limits a read to goals whose current target is
	// ConversationID; without it a read lists the standing agent's goals.
	ThisConversation bool `json:"this_conversation,omitempty"`
	// ExcludeCompleted leaves completed goals out of a read.
	ExcludeCompleted bool `json:"exclude_completed,omitempty"`
	// UnfinishedOnly leaves completed and stopped goals out of a list read.
	UnfinishedOnly bool `json:"unfinished_only,omitempty"`
}
