package config

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadDAGAgents takes one configuration snapshot, releases the configuration read,
// then resolves elected Palace summaries. Review uses this display-only path;
// DAG QueryDAG hydrates later through HydrateDAGAgents.
func (a *Authority) ReadDAGAgents(ctx context.Context, ids []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error) {
	if a == nil || a.homes == nil {
		return 0, nil, agentUnavailable("projection_authority_unavailable")
	}
	revision, rows, err := a.SnapshotDAGAgents(ctx, ids)
	if err != nil {
		return 0, nil, err
	}
	rows, err = a.HydrateDAGAgents(ctx, revision, rows)
	return revision, rows, err
}

// maxDAGAgentProjection bounds the distinct agents one projection resolves;
// each costs a Palace read in HydrateDAGAgents.
const maxDAGAgentProjection = 33

// SnapshotDAGAgents shares the caller's cold snapshot without delivering config
// subscribers or exposing instructions, credentials, or binding secrets.
func (a *Authority) SnapshotDAGAgents(ctx context.Context, ids []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error) {
	if a == nil {
		return 0, nil, agentUnavailable("projection_owner_or_bound")
	}
	// The bound counts distinct agents, not the caller's list. QueryDAG passes
	// the parent plus one id per task, so a 119-task run with one worker agent
	// sends 120 ids naming 2 agents; bounding the raw list refused every
	// per-run read of a run with more than 32 tasks.
	unique := make(map[seam.OpaqueID]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			unique[id] = true
		}
	}
	if len(unique) > maxDAGAgentProjection {
		return 0, nil, agentUnavailable("projection_owner_or_bound")
	}
	revision := a.Current().Revision
	ordered := make([]string, 0, len(unique))
	for id := range unique {
		ordered = append(ordered, string(id))
	}
	sort.Strings(ordered)
	out := make([]seam.DAGAgentSummary, 0, len(ordered))
	for _, id := range ordered {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		row := seam.DAGAgentSummary{StandingAgentID: seam.OpaqueID(id)}
		out = append(out, row)
	}
	return revision, out, nil
}

// HydrateDAGAgents resolves Palace-backed summary fields after the caller has
// finished its own read. The rows remain tied to the exact config
// revision ReadDAGAgents observed; lane dismissal metadata is retained.
func (a *Authority) HydrateDAGAgents(ctx context.Context, revision uint64, agents []seam.DAGAgentSummary) ([]seam.DAGAgentSummary, error) {
	out := make([]seam.DAGAgentSummary, len(agents))
	copy(out, agents)
	for i := range out {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if out[i].Enabled != nil || out[i].DefinitionRefusal != nil {
			continue
		}
		if a.shouldDeferDAGAgentSummary() {
			a.standingAgentSummaryPending(out[i].StandingAgentID)
			continue
		}
		prepared, err := a.PrepareStandingAgent(ctx, revision, out[i].StandingAgentID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out[i].DefinitionRefusal = a.dagAgentRefusal(out[i].StandingAgentID, out[i].DefinitionRevision, err)
			continue
		}
		definition := prepared.value
		if definition == nil {
			continue
		}
		out[i].DefinitionRevision = definition.Revision
		out[i].DisplayName = definition.DisplayName
		enabled := definition.Enabled
		out[i].Enabled = &enabled
	}
	return out, nil
}

// shouldDeferDAGAgentSummary reports that the Palace agents reader isn't
// installed yet. Boot reads the DAG before the Palace is open (observed
// 2026-11-29 15:08:40.10 for agent:gormwright:main, 408 ms before "palace agents
// database ready"), so a read here reports a refusal that has not happened.
// The row stays unresolved and the next read after the install hydrates it.
func (a *Authority) shouldDeferDAGAgentSummary() bool {
	return a != nil && a.standingAgentEntries() == nil
}

func (a *Authority) standingAgentSummaryPending(id seam.OpaqueID) {
	if a == nil || a.log == nil {
		return
	}
	a.standingPendingOnce.Do(func() {
		a.log.Debug("standing agent summaries wait for the Palace agents reader", "module", "agents", "standing_agent_id", id,
			"cause", "palace_agents_reader_not_installed", "effect", "this read leaves the agent unresolved; the next DAG read after the install hydrates it")
	})
}

func (a *Authority) dagAgentRefusal(id seam.OpaqueID, revision uint64, err error) *seam.StandingAgentRefusal {
	refusal := standingReadRefusal(id, revision, err)
	if a != nil && a.log != nil {
		attrs := []any{"effect", "this standing agent is missing from the list shown", "module", "agents", "standing_agent_id", id,
			"definition_revision", revision, "code", refusal.Code, "cause", refusal.Cause}
		if causeType := refusalCauseType(err); causeType != "" {
			attrs = append(attrs, "cause_type", causeType)
		}
		a.log.Warn("standing agent summary unavailable", attrs...)
	}
	return &refusal
}
