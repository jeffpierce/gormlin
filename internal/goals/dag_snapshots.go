package goals

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DAGSnapshot is one goal operation snapshot selected for a goal owner, with
// the child-origin link recorded on the goal for it and the snapshot of its
// parent operation when it has one.
type DAGSnapshot struct {
	Snapshot            seam.GoalExecutionSnapshot
	LinkedChildOriginID seam.OpaqueID
	Parent              *seam.GoalExecutionSnapshot
}

// GoalDAGSnapshots returns the primary and delegated operation snapshots of
// one goal owner (goal, principal, standing agent) held in this process.
func (s *Store) GoalDAGSnapshots(_ context.Context, q seam.GoalDAGRunQuery) ([]DAGSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	goals, err := s.all()
	if err != nil {
		return nil, err
	}
	var out []DAGSnapshot
	for _, snap := range s.ops.snapshots {
		if snap.GoalID != q.GoalID || snap.StandingAgentID != q.StandingAgentID ||
			(snap.WorkRole != "primary" && snap.WorkRole != "delegated") {
			continue
		}
		item := DAGSnapshot{Snapshot: snap}
		if snap.WorkOriginID != "" {
			if owner, idx := findChild(goals, snap.WorkOriginID); owner != nil && owner.id() == snap.GoalID {
				c := owner.body.Children[idx]
				if c.GoalRevision == snap.GoalRevision && c.ParentOperationID == snap.ParentOperationID {
					item.LinkedChildOriginID = c.WorkOriginID
				}
			}
		}
		if parent, ok := s.ops.snapshots[snap.ParentOperationID]; ok && snap.ParentOperationID != "" {
			p := parent
			item.Parent = &p
		}
		out = append(out, item)
	}
	s.log.Debug("goal DAG snapshots", "module", "goals", "goal_id", q.GoalID, "snapshots", len(out))
	return out, nil
}
