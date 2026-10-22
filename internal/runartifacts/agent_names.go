package runartifacts

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const agentNameBatch = 33

func (s *Store) readRunAgentNames(ctx context.Context, endpoint seam.SurfaceEndpoint, run seam.OpaqueID) map[seam.OpaqueID]string {
	out := map[seam.OpaqueID]string{}
	if s == nil || s.ledger == nil {
		return out
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		s.logAgentNameIssue(ctx, run, "proposal_ids_unavailable", 0, fmt.Sprintf("%T", err))
		return out
	}
	if s.endpoints != nil {
		err = s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint)
	}
	ids := make([]seam.OpaqueID, 0)
	if err == nil {
		var rows *sql.Rows
		rows, err = tx.Query(ctx, `SELECT DISTINCT json_extract(snapshot_json,'$.standing_agent_id') FROM review_proposals WHERE principal_id=? AND run_id=? AND json_extract(snapshot_json,'$.standing_agent_id')<>'' ORDER BY 1`, string(endpoint.PrincipalID), string(run))
		if err == nil {
			for rows.Next() {
				var id string
				if err = rows.Scan(&id); err != nil {
					break
				}
				ids = append(ids, seam.OpaqueID(id))
			}
			if err == nil {
				err = rows.Err()
			}
			_ = rows.Close()
		}
	}
	closeErr := tx.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		s.logAgentNameIssue(ctx, run, "proposal_ids_unavailable", len(ids), fmt.Sprintf("%T", err))
		return out
	}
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
