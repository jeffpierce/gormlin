package seam

import "context"

const (
	// CodeAgentBusy refuses retiring an agent that has a running turn or job.
	CodeAgentBusy Code = "ERR-AGENT-BUSY"
	// CodeAgentProtected refuses retiring Prime, retiring an agent whose
	// entries another agent uses, retire/restore by a non-Prime agent, and a
	// second active agent_def for an agent id that already has one.
	CodeAgentProtected Code = "ERR-AGENT-PROTECTED"
)

// Schema names of the retire, restore and retired-list routes. The bridge
// registers them; the generated TypeScript wire layer exports the same strings.
const (
	SchemaAgentRetire  = "gormlin.agent.retire.v1"
	SchemaAgentRestore = "gormlin.agent.restore.v1"
	SchemaAgentRetired = "gormlin.agent.retired.v1"
)

// AgentLifecycleAction is what a receipt records was done.
type AgentLifecycleAction string

const (
	AgentActionRetire  AgentLifecycleAction = "retire"
	AgentActionRestore AgentLifecycleAction = "restore"
)

// AgentLifecycleRequest names the one standing agent to retire or restore.
type AgentLifecycleRequest struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
}

// RetiredAgentsReply answers the retired-agents read.
type RetiredAgentsReply struct {
	RetiredAgents []RetiredStandingAgent `json:"retired_agents"`
}

// StandingAgentRetirement is the receipt of one retire or restore. Entries are
// the agents-database entry numbers whose archived flag this operation changed.
type StandingAgentRetirement struct {
	StandingAgentID OpaqueID             `json:"standing_agent_id"`
	Action          AgentLifecycleAction `json:"action"`
	DisplayName     string               `json:"display_name"`
	AgentDefEntry   int64                `json:"agent_def_entry"`
	Entries         []int64              `json:"entries"`
}

// RetiredStandingAgent is an agent whose agent_def is archived and so can be restored.
type RetiredStandingAgent struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	DisplayName     string   `json:"display_name"`
	AgentDefEntry   int64    `json:"agent_def_entry"`
}

// StandingAgentLifecycle retires (archives the agent_def, soul, role and
// agent_instructions entries; the agent leaves the roster and route choices)
// and restores a standing agent (project lead, 2026-11-02: "Approved").
type StandingAgentLifecycle interface {
	RetireStandingAgent(ctx context.Context, id OpaqueID) (StandingAgentRetirement, error)
	RestoreStandingAgent(ctx context.Context, id OpaqueID) (StandingAgentRetirement, error)
	ListRetiredStandingAgents(ctx context.Context) ([]RetiredStandingAgent, error)
}
