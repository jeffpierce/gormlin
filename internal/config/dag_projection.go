package config

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadDAGAgents takes one configuration snapshot, releases the ledger read,
// then resolves elected Palace summaries. Review uses this display-only path;
// DAG QueryDAG can retain its own shared read transaction and hydrate later.
func (a *Authority) ReadDAGAgents(ctx context.Context, ids []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error) {
	if a == nil || a.ledger == nil {
		return 0, nil, agentUnavailable("projection_authority_unavailable")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return 0, nil, err
	}
	revision, rows, err := a.ReadDAGAgentsTx(ctx, tx, ids)
	closeErr := tx.Close()
	if err != nil {
		return 0, nil, err
	}
	if closeErr != nil {
		return 0, nil, closeErr
	}
	rows, err = a.HydrateDAGAgents(ctx, revision, rows)
	return revision, rows, err
}

// ReadDAGAgentsTx shares the caller's cold snapshot without delivering config
// subscribers or exposing instructions, credentials, or binding secrets.
func (a *Authority) ReadDAGAgentsTx(ctx context.Context, tx *ledger.ReadTx, ids []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error) {
	if a == nil || tx == nil || !tx.BelongsTo(a.ledger) || len(ids) > 33 {
		return 0, nil, agentUnavailable("projection_owner_or_bound")
	}
	var revision uint64
	if err := tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&revision); err != nil {
		return 0, nil, err
	}
	unique := make(map[seam.OpaqueID]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			unique[id] = true
		}
	}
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
// closed its ledger read transaction. The rows remain tied to the exact config
// revision ReadDAGAgentsTx observed; lane dismissal metadata is retained.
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

func (a *Authority) dagAgentRefusal(id seam.OpaqueID, revision uint64, err error) *seam.StandingAgentRefusal {
	refusal := standingReadRefusal(id, revision, err)
	if a != nil && a.log != nil {
		a.log.Warn("standing agent summary unavailable", "module", "agents", "standing_agent_id", id,
			"definition_revision", revision, "code", refusal.Code, "cause", refusal.Cause)
	}
	return &refusal
}
