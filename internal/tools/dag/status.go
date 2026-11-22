package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fullStatus is the detail=true reply: the snapshot as the Board reads it, plus blocked dependencies.
type fullStatus struct {
	seam.DAGSnapshot
	Blocked []blockedTask `json:"blocked,omitempty"`
}

func statusView(p params) string {
	switch {
	case p.RunID == "":
		return "list"
	case p.Detail:
		return "full"
	}
	return "compact"
}

// status answers status. A run_id gets the compact view unless detail=true; no run_id lists recent runs.
func status(ctx context.Context, cfg Config, p params) (any, error) {
	snap, err := cfg.Control.QueryDAG(ctx, seam.DAGQuery{Endpoint: cfg.Endpoint, RunID: p.RunID, BeforeSequence: p.BeforeSequence, Limit: p.Limit})
	if err != nil || p.RunID == "" {
		return snap, err
	}
	c := compact(snap)
	if p.Detail {
		return fullStatus{DAGSnapshot: snap, Blocked: c.Blocked}, nil
	}
	return c, nil
}
