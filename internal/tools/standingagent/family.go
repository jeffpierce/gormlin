package standingagent

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type Config struct {
	Lifetime context.Context
	Agents   seam.StandingAgentEntries
	// Lifecycle retires and restores agents. Those actions require full authority.
	Lifecycle seam.StandingAgentLifecycle
	Log       *slog.Logger
}

type request struct {
	Action          string        `json:"action"`
	StandingAgentID seam.OpaqueID `json:"standing_agent_id"`
}

type agentSummary struct {
	StandingAgentID   seam.OpaqueID `json:"standing_agent_id"`
	DisplayName       string        `json:"display_name"`
	Enabled           bool          `json:"enabled"`
	Standing          bool          `json:"standing"`
	AgentDefEntry     int64         `json:"agent_def_entry"`
	SoulEntry         int64         `json:"soul_entry,omitempty"`
	RoleEntry         int64         `json:"role_entry,omitempty"`
	InstructionsEntry int64         `json:"agent_instructions_entry,omitempty"`
}

type listReply struct {
	Database            string                      `json:"database"`
	YourStandingAgentID seam.OpaqueID               `json:"your_standing_agent_id"`
	StandingAgents      []agentSummary              `json:"standing_agents"`
	Unreadable          []seam.StandingAgentRefusal `json:"unreadable,omitempty"`
}

const usage = `standing_agent takes {"action":"list"|"retired"} or {"action":"retire"|"restore","standing_agent_id":"..."}.`

// Handler lists agents from their Palace entries. Changing an agent is plain
// Palace editing of those entries (project lead, 2026-10-27).
func Handler(cfg Config) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Agents == nil {
			return errorResult("The Palace agents database is unavailable."), nil
		}
		var p request
		if err := json.Unmarshal(call.Arguments, &p); err != nil {
			return errorResult(usage), nil
		}
		switch p.Action {
		case "list":
		case "retired", "retire", "restore":
			return lifecycleAction(ctx, cfg, p)
		default:
			return errorResult(usage), nil
		}
		agents, refusals, err := cfg.Agents.ListStandingAgents(ctx)
		if err != nil {
			return errorResult("Standing agents could not be read from the Palace: " + err.Error()), nil
		}
		reply := listReply{Database: "agents", YourStandingAgentID: seam.OpaqueID(tools.ExecutionContextFrom(ctx).StandingAgentID),
			StandingAgents: make([]agentSummary, 0, len(agents)), Unreadable: refusals}
		for _, a := range agents {
			reply.StandingAgents = append(reply.StandingAgents, agentSummary{StandingAgentID: a.StandingAgentID, DisplayName: a.DisplayName,
				Enabled: a.Enabled, Standing: a.Standing, AgentDefEntry: a.AgentDefEntry, SoulEntry: a.SoulEntry, RoleEntry: a.RoleEntry,
				InstructionsEntry: a.InstructionsEntry})
		}
		return tools.JSONResult(reply)
	}
}

func errorResult(message string) tools.ToolResult {
	result := tools.TextResult(message)
	result.IsError = true
	return result
}
