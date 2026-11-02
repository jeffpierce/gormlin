package seam

import "context"

const (
	// CodeAgentBusy refuses retiring an agent that has a running turn or job.
	CodeAgentBusy Code = "ERR-AGENT-BUSY"
	// CodeAgentProtected refuses retiring Prime, retiring an agent whose
	// entries another agent uses, and retire/restore by a non-Prime agent.
	CodeAgentProtected Code = "ERR-AGENT-PROTECTED"
)

// StandingAgentRetirement is the receipt of one retire or restore. Entries are
// the agents-database entry numbers whose archived flag this operation changed.
type StandingAgentRetirement struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Action          string   `json:"action"` // "retire" | "restore"
	DisplayName     string   `json:"display_name"`
	AgentDefEntry   int64    `json:"agent_def_entry"`
	Entries         []int64  `json:"entries"`
}

// RetiredStandingAgent is an agent whose agent_def is archived and so can be restored.
type RetiredStandingAgent struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	DisplayName     string   `json:"display_name"`
	AgentDefEntry   int64    `json:"agent_def_entry"`
}

// StandingAgentLifecycle retires (archives the agent_def, soul, role and
// agent_instructions entries; the agent leaves the roster and route choices)
// and restores a standing agent (Jeff, 2026-11-02: "Approved").
type StandingAgentLifecycle interface {
	RetireStandingAgent(ctx context.Context, id OpaqueID) (StandingAgentRetirement, error)
	RestoreStandingAgent(ctx context.Context, id OpaqueID) (StandingAgentRetirement, error)
	ListRetiredStandingAgents(ctx context.Context) ([]RetiredStandingAgent, error)
}
