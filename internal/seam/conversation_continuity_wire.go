package seam

// Schema names for the saved-selection, saved-tabs and agent-destination reads
// and writes.
const (
	SchemaConversationSelection   = "gormlin.conversation.selection.v1"
	SchemaAgentRoute              = "gormlin.conversation.agent-route.v1"
	SchemaConversationWindowState = "gormlin.conversation.window-state.v1"
)

// ConversationSelectionReply carries the saved conversation selection.
type ConversationSelectionReply struct {
	SchemaVersion string                `json:"schema_version"`
	Selection     ConversationSelection `json:"selection"`
}

// WindowConversationStateReply carries the saved chat tabs of this window.
type WindowConversationStateReply struct {
	SchemaVersion string                  `json:"schema_version"`
	WindowState   WindowConversationState `json:"window_state"`
}

// AgentRouteQuery reads one standing agent's destination.
type AgentRouteQuery struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
}

// AgentRouteReadReply carries a standing agent's destination.
type AgentRouteReadReply struct {
	SchemaVersion string        `json:"schema_version"`
	AgentRoute    StandingRoute `json:"agent_route"`
}

// AgentRouteSelectReply is the receipt for selecting a standing agent's destination.
type AgentRouteSelectReply struct {
	SchemaVersion string        `json:"schema_version"`
	CommandID     OpaqueID      `json:"command_id"`
	ReceiptID     OpaqueID      `json:"receipt_id"`
	AgentRoute    StandingRoute `json:"agent_route"`
}
