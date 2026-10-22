package config

import (
	"context"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// readStandingAgents keeps one bad source local to that identity. The config
// revision and other agents remain readable so Admin can show the refusal and
// the operator can repair it without losing unrelated controls.
func (a *Authority) readStandingAgents(ctx context.Context, snapshot Snapshot) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	definitions := []seam.StandingAgentDefinition{}
	refusals := []seam.StandingAgentRefusal{}
	if len(snapshot.Config.StandingAgentRevisions) == 0 {
		return definitions, refusals, nil
	}
	if a == nil || a.ledger == nil {
		return nil, nil, agentUnavailable("definitions_unavailable")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(snapshot.Config.StandingAgentRevisions))
	for id := range snapshot.Config.StandingAgentRevisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	sources := make([]seam.StandingAgentElectedSource, 0)
	for _, rawID := range ids {
		if err := ctx.Err(); err != nil {
			_ = tx.Close()
			return nil, nil, err
		}
		id, revision := seam.OpaqueID(rawID), snapshot.Config.StandingAgentRevisions[rawID]
		source, readErr := electedSourceIfPresent(ctx, tx, id, revision)
		if err := ctx.Err(); err != nil {
			_ = tx.Close()
			return nil, nil, err
		}
		if readErr != nil {
			refusals = append(refusals, standingReadRefusal(id, revision, readErr))
			continue
		}
		if source != nil {
			sources = append(sources, *source)
			continue
		}
		definition, readErr := standingagent.ReadDefinition(ctx, tx, id, revision)
		if readErr == nil {
			if standingagent.ValidateDefinition(*definition, bindingSet(snapshot.Config)) != nil {
				readErr = agentUnavailable("definition_binding_invalid")
			}
		}
		if readErr != nil {
			refusals = append(refusals, standingReadRefusal(id, revision, readErr))
			continue
		}
		definitions = append(definitions, *definition)
	}
	if err := tx.Close(); err != nil {
		return nil, nil, err
	}
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		definition, readErr := a.resolveElected(ctx, source)
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if readErr != nil {
			refusals = append(refusals, standingReadRefusal(source.StandingAgentID, source.Revision, readErr))
			continue
		}
		definitions = append(definitions, *definition)
	}
	sort.Slice(definitions, func(i, j int) bool { return definitions[i].StandingAgentID < definitions[j].StandingAgentID })
	sort.Slice(refusals, func(i, j int) bool { return refusals[i].StandingAgentID < refusals[j].StandingAgentID })
	return definitions, refusals, nil
}

func standingReadRefusal(id seam.OpaqueID, revision uint64, err error) seam.StandingAgentRefusal {
	refusal := seam.StandingAgentRefusal{StandingAgentID: id, Revision: revision, Code: seam.CodeRouteUnavailable, Cause: "definition_read_failed"}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		refusal.Code = typed.Code
		refusal.Cause = safeStandingCause(typed.UnderlyingCause.Type)
	}
	return refusal
}

func safeStandingCause(cause string) string {
	if len(cause) == 0 || len(cause) > 128 {
		return "unknown"
	}
	for _, c := range cause {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' || c == ':' {
			continue
		}
		return "unknown"
	}
	return cause
}
