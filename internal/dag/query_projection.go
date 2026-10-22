package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) projectRunSummary(ctx context.Context, q queryer, run *seam.DAGRunSummary) error {
	if err := q.QueryRow(ctx, "SELECT stop_requested FROM dag_runs WHERE run_id=?", string(run.RunID)).Scan(&run.StopRequested); err != nil {
		return err
	}
	rows, err := q.Query(ctx, "SELECT state,CASE WHEN current_attempt_id IS NULL OR current_attempt_id='' THEN 0 ELSE 1 END,COUNT(*) FROM dag_tasks WHERE run_id=? GROUP BY state,2", string(run.RunID))
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := seam.DAGTaskCounts{}
	for rows.Next() {
		var state string
		var attempted, count int
		if err = rows.Scan(&state, &attempted, &count); err != nil {
			return err
		}
		counts.Total += count
		switch state {
		case "completed":
			counts.Completed += count
		case "failed":
			counts.Failed += count
		case "cancelled":
			counts.Cancelled += count
		case "held":
			counts.Held += count
		case "running":
			counts.Active += count
		case "pending", "ready":
			if attempted != 0 {
				counts.Active += count
			} else {
				counts.Pending += count
			}
		default:
			counts.Unknown += count
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	run.Progress = &counts
	return nil
}

func (s *Store) projectSnapshot(ctx context.Context, tx *ledger.ReadTx, principal string, out *seam.DAGSnapshot) error {
	for i := range out.Runs {
		if err := s.projectRunSummary(ctx, tx, &out.Runs[i]); err != nil {
			return err
		}
	}
	ids := []seam.OpaqueID{}
	if out.Run != nil {
		if err := s.projectRunSummary(ctx, tx, &out.Run.DAGRunSummary); err != nil {
			return err
		}
		ids = append(ids, out.Run.Parent.StandingAgentID)
		for _, task := range out.Run.Tasks {
			ids = append(ids, task.Spec.StandingAgentID)
		}
	}
	var err error
	out.ConfigurationRevision, out.Agents, err = s.configuration.ReadDAGAgentsTx(ctx, tx, ids)
	if err != nil || out.Run == nil {
		return err
	}
	for i := range out.Agents {
		meta, e := s.laneDismissal(ctx, tx, seam.OpaqueID(principal), out.Run, out.Agents[i])
		if e != nil {
			return e
		}
		out.Agents[i].Dismissal = meta
	}
	return nil
}
