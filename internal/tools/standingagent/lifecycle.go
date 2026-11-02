package standingagent

import (
	"context"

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
	caller := seam.OpaqueID(tools.ExecutionContextFrom(ctx).StandingAgentID)
	if p.Action == "retired" {
		retired, err := cfg.Lifecycle.ListRetiredStandingAgents(ctx)
		if err != nil {
			return errorResult("Retired agents could not be read: " + err.Error()), nil
		}
		return tools.JSONResult(retiredReply{RetiredAgents: retired})
	}
	if caller != seam.StandingAgentID {
		err := seam.TypedError{Code: seam.CodeAgentProtected, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         string(seam.CodeAgentProtected) + ": only Prime (" + string(seam.StandingAgentID) + ") can " + p.Action + " an agent. Ask Prime to do it.",
			UnderlyingCause: seam.UnderlyingCause{Source: "tools.standingagent", Type: "only_prime_may_" + p.Action}}
		if cfg.Log != nil {
			cfg.Log.Info("agent."+p.Action+" refused", "module", "agents", "receipt", true, "caller", caller, "standing_agent_id", p.StandingAgentID, "outcome", "refused", "cause", err.UnderlyingCause.Type)
		}
		return errorResult(err.Error()), nil
	}
	if p.StandingAgentID == "" {
		return errorResult(usage), nil
	}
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
