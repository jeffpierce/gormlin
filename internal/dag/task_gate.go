package dag

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// taskGates maps each pending task without an attempt that waits, directly or
// through other such waiting tasks, on a held task to the nearest held task in
// dependency order. A held task needs a ruling before anything behind it can
// start, so the wait is a gate rather than ordinary progress. A run whose Stop
// was requested gates nothing: its waiting tasks wait on the stop instead.
func taskGates(r *runDoc) map[seam.OpaqueID]seam.OpaqueID {
	gates := map[seam.OpaqueID]seam.OpaqueID{}
	if r.StopRequested {
		return gates
	}
	parents := map[seam.OpaqueID][]seam.OpaqueID{}
	for _, e := range r.Edges {
		parents[e.Child] = append(parents[e.Child], e.Parent)
	}
	settled := map[seam.OpaqueID]bool{}
	var gate func(t *taskDoc, visiting map[seam.OpaqueID]bool) seam.OpaqueID
	gate = func(t *taskDoc, visiting map[seam.OpaqueID]bool) seam.OpaqueID {
		if settled[t.ID] {
			return gates[t.ID]
		}
		if t.State != "pending" || t.Current != "" || visiting[t.ID] {
			return ""
		}
		visiting[t.ID] = true
		var found seam.OpaqueID
		for _, id := range parents[t.ID] {
			parent := r.task(id)
			if parent == nil {
				continue
			}
			if parent.State == "held" && parent.QueuedRetry == nil {
				found = parent.ID
				break
			}
			if through := gate(parent, visiting); through != "" {
				found = through
				break
			}
		}
		settled[t.ID] = true
		if found != "" {
			gates[t.ID] = found
		}
		return found
	}
	for _, t := range r.Tasks {
		gate(t, map[seam.OpaqueID]bool{})
	}
	return gates
}

// logTaskGate records why a projected task is shown as gated.
func logTaskGate(ctx context.Context, log *slog.Logger, r *runDoc, taskID, heldID seam.OpaqueID) {
	if !log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	reason := ""
	if held := r.task(heldID); held != nil {
		reason = held.Reason
	}
	log.DebugContext(ctx, "DAG task gated", "module", "dag", "run_id", r.RunID, "run_revision", r.Revision, "task_id", taskID,
		"gated_by", heldID, "gate_reason", reason, "cause", "a task this one waits on is held for a ruling")
}
