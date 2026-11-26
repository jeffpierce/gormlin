package seam

const (
	PrimaryAgentTurnProvenance      = "primary_agent_turn"
	AgentWakeProvenance             = "agent_wake"
	StandingAgentLacksFullAuthority = "standing_agent_lacks_full_authority"
	StandingAgentFullAuthorityHelp  = "To grant access, use Admin > Standing agents > Same authority as Prime."
)

// StandingAgentFullAuthorityEdit changes one operator-owned grant.
type StandingAgentFullAuthorityEdit struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Granted         bool     `json:"granted"`
}

// StandingAgentAuthorityReader reads the current operator-owned grant.
type StandingAgentAuthorityReader interface {
	HasStandingAgentFullAuthority(OpaqueID) bool
}
