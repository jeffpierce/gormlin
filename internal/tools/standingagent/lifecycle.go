package standingagent

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type retiredReply struct {
	RetiredAgents []seam.RetiredStandingAgent `json:"retired_agents"`
}

// lifecycleAction runs retire, restore or retired. Retire and restore are
// Prime-only, like every other change to which agents exist (the Palace role
// guard); the refusal is receipted with who asked.
func lifecycleAction(ctx context.Context, cfg Config, p request) (tools.ToolResult, error) {
	if cfg.Lifecycle == nil {
		return errorResult("Retiring and restoring agents is unavailable on this host."), nil
	}
	if p.Action == "retired" {
		retired, err := cfg.Lifecycle.ListRetiredStandingAgents(ctx)
		if err != nil {
			return errorResult("Retired agents could not be read: " + err.Error()), nil
		}
		return tools.JSONResult(retiredReply{RetiredAgents: retired})
	}
	exec := tools.ExecutionContextFrom(ctx)
	provenance, refusal := tools.PrimeMutationAuthority(ctx)
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	log = log.With("module", "agents", "receipt", true, "caller", exec.StandingAgentID,
		"standing_agent_id", p.StandingAgentID, "operation_id", exec.OperationID, "tool_call_id", exec.ToolCallID, "provenance", provenance)
	if refusal != "" {
		err := seam.TypedError{Code: seam.CodeAgentProtected, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         string(seam.CodeAgentProtected) + ": To " + p.Action + " an agent, ask Prime in a primary conversation.",
			UnderlyingCause: seam.UnderlyingCause{Source: "tools.standingagent", Type: "only_prime_may_" + p.Action}}
		log.Info("agent."+p.Action+" refused", "outcome", "refused", "cause", err.UnderlyingCause.Type, "provenance_cause", refusal)
		return errorResult(err.Error()), nil
	}
	if p.StandingAgentID == "" {
		return errorResult(usage), nil
	}
	log.Info("agent."+p.Action+" allowed", "outcome", "allowed", "cause", "authorized_prime_provenance")
	var out seam.StandingAgentRetirement
	var err error
	if p.Action == "retire" {
		out, err = cfg.Lifecycle.RetireStandingAgent(ctx, p.StandingAgentID)
	} else {
		out, err = cfg.Lifecycle.RestoreStandingAgent(ctx, p.StandingAgentID)
	}
	if err != nil {
		return errorResult(err.Error()), nil
	}
	return tools.JSONResult(out)
}
