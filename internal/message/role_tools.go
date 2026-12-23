package message

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
)

// admitRole resolves the tool set the agent's role grants and the provider
// tool definitions narrowed to it (project lead, 2026-11-01). Prime always has every
// tool, whatever its role says; a role with no tool list, and an agent with no
// agent_def, have every tool. A list that names an unregistered tool refuses
// the turn at the point of cause rather than guessing what was meant.
func (a *Authority) admitRole(id seam.OpaqueID, def *seam.StandingAgentDefinition) (*tools.AdmittedTools, []seam.ToolDefinition, *seam.TypedError) {
	all := copiedHostDefinitions(a.toolRegistry)
	if a.toolRegistry == nil || id == seam.StandingAgentID || def == nil || def.Tools == nil {
		return tools.AdmitEverything(string(id)), all, nil
	}
	role := fmt.Sprintf("%s (role entry #%d)", id, def.RoleEntry)
	admitted, err := tools.ResolveAdmitted(role, *def.Tools, a.toolRegistry.Definitions())
	if err != nil {
		return nil, nil, standingAgentError(seam.CodeAgentUnavailable, "role_tools_invalid", err.Error())
	}
	filtered, err := admitted.FilterDefinitions(palace.ModelFacingDefinitions(a.toolRegistry.Definitions()))
	if err != nil {
		return nil, nil, standingAgentError(seam.CodeAgentUnavailable, "role_tools_unfilterable", err.Error())
	}
	slog.Info("role tools admitted", "receipt", true, "module", "message", "decision_point", "role_admission",
		"standing_agent_id", id, "role_entry", def.RoleEntry, "admitted_subjects", len(admitted.Subjects()),
		"advertised_tools", len(filtered))
	return admitted, toSeamDefinitions(filtered), nil
}

// applyFullAuthorityCatalog advertises Prime's tool set for a qualifying turn.
// Keep job.admitted as the baseline so the registry can enforce a later revoke.
func (a *Authority) applyFullAuthorityCatalog(ctx context.Context, job *dispatchJob) {
	if job.admitted.Allows("*", "*") {
		return
	}
	provenance, refusal := tools.PrimeMutationAuthority(ctx)
	a.logWith(job.op.operationID, job.op.traceID).Info("standing agent tool catalog authority checked", "module", "message", "receipt", true,
		"standing_agent_id", job.cmd.StandingAgentID, "provenance", provenance, "provenance_cause", refusal, "allowed", refusal == "")
	if refusal != "" {
		return
	}
	job.hostDefinitions = a.withJobsWorkerTools(copiedHostDefinitions(a.toolRegistry), tools.IsJobsWorker(job.cmd.Origin))
	job.toolLoad = a.newToolLoad(job.op, job.hostDefinitions, job.cmd.Origin)
}

func toSeamDefinitions(defs []tools.ToolDefinition) []seam.ToolDefinition {
	out := make([]seam.ToolDefinition, 0, len(defs))
	for _, d := range defs {
		out = append(out, seam.ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: append([]byte(nil), d.InputSchema...)})
	}
	return out
}

// admitRestoredRole re-resolves the role for an operation restored from a
// policy park, which carries no definition of its own.
func (a *Authority) admitRestoredRole(ctx context.Context, job *dispatchJob) error {
	var def *seam.StandingAgentDefinition
	if a.standingAgents != nil && job.cmd.StandingAgentID != seam.StandingAgentID {
		var err error
		if def, err = a.standingAgents.ResolveStandingAgent(ctx, job.op.configRevision, job.cmd.StandingAgentID); err != nil {
			return fmt.Errorf("message: restored operation could not re-read its role: %w", err)
		}
	}
	admitted, defs, typed := a.admitRole(job.cmd.StandingAgentID, def)
	if typed != nil {
		return fmt.Errorf("message: restored operation role tools: %s", typed.Message)
	}
	defs = a.withJobsWorkerTools(defs, tools.IsJobsWorker(job.cmd.Origin))
	job.admitted, job.hostDefinitions = admitted, defs
	job.toolLoad = a.newToolLoad(job.op, defs, job.cmd.Origin)
	return nil
}
