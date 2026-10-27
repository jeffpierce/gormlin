package runartifacts

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const agentNameBatch = 33

func (s *Store) readRunAgentNames(ctx context.Context, endpoint seam.SurfaceEndpoint, run seam.OpaqueID) map[seam.OpaqueID]string {
	out := map[seam.OpaqueID]string{}
	if s == nil || s.sources == nil {
		return out
	}
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointReadTx(ctx, nil, endpoint); err != nil {
			s.logAgentNameIssue(ctx, run, "proposal_ids_unavailable", 0, fmt.Sprintf("%T", err))
			return out
		}
	}
	proposals, err := s.sources.ReviewProposals(ctx, string(endpoint.PrincipalID), run)
	if err != nil {
		s.logAgentNameIssue(ctx, run, "proposal_ids_unavailable", 0, fmt.Sprintf("%T", err))
		return out
	}
	seen := map[string]bool{}
	ids := make([]seam.OpaqueID, 0)
	for _, proposal := range proposals {
		var snapshot struct {
			StandingAgentID string `json:"standing_agent_id"`
		}
		if json.Unmarshal([]byte(proposal.SnapshotJSON), &snapshot) == nil && snapshot.StandingAgentID != "" && !seen[snapshot.StandingAgentID] {
			seen[snapshot.StandingAgentID] = true
			ids = append(ids, seam.OpaqueID(snapshot.StandingAgentID))
		}
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	if len(ids) == 0 {
		return out
	}
	if s.agentNames == nil {
		s.logAgentNameIssue(ctx, run, "agent_name_reader_unavailable", len(ids), "")
		return out
	}
	for len(ids) > 0 {
		batch := ids
		if len(batch) > agentNameBatch {
			batch = batch[:agentNameBatch]
		}
		ids = ids[len(batch):]
		revision, rows, readErr := s.agentNames.ReadDAGAgents(ctx, batch)
		if readErr != nil {
			s.logAgentNameIssue(ctx, run, "agent_name_read_failed", len(batch), fmt.Sprintf("%T", readErr))
			continue
		}
		allowed := make(map[seam.OpaqueID]bool, len(batch))
		for _, id := range batch {
			allowed[id] = true
		}
		found := make(map[seam.OpaqueID]bool, len(batch))
		for _, row := range rows {
			if !allowed[row.StandingAgentID] {
				continue
			}
			if row.DisplayName != "" {
				out[row.StandingAgentID] = row.DisplayName
				found[row.StandingAgentID] = true
			}
		}
		missing := len(batch) - len(found)
		if missing > 0 {
			s.logAgentNameIssue(ctx, run, "agent_name_unobserved", missing, fmt.Sprintf("configuration_revision=%d", revision))
		}
	}
	return out
}

func (s *Store) logAgentNameIssue(ctx context.Context, run seam.OpaqueID, cause string, count int, detail string) {
	if s == nil || s.log == nil {
		return
	}
	s.log.WarnContext(ctx, "run artifact agent attribution incomplete", "run_id", run, "missing_names", count, "cause", cause, "detail", detail)
}
