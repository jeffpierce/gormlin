package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryGrant is what qualifying a retry decided: who asked, whether that
// caller may reopen a stopped run or start an interrupted task again, the
// direct kind when no further source proof was needed, and the reopen
// authority for a stopped run.
type retryGrant struct {
	by      ruler
	allowed bool
	direct  string
	reopen  *runReopen
	native  *seam.DAGNativeAbandonRetryReceipt
}

func (s *Store) qualifyRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, source *attemptDoc) (retryGrant, error) {
	var g retryGrant
	var err error
	if g.by, g.allowed, err = s.retryRuler(ctx, run, cmd); err != nil {
		return g, err
	}
	if run.StopRequested {
		if !g.allowed {
			return g, held("run_stop_requested", "This run was stopped. "+notYoursText)
		}
		if g.reopen, err = newRunReopen(run, cmd.TaskID, g.by); err != nil {
			return g, err
		}
	}
	if cmd.Recovery == nil {
		return g, s.qualifyPlainRetry(ctx, run, cmd, source.WorkOriginID, &g)
	}
	g.native, err = s.qualifyNativeRecoveryRetry(ctx, source, cmd.Recovery)
	if err == nil {
		g.direct = directInterrupted
	}
	return g, err
}

// descendantAttempts reports whether any task downstream of root has an attempt.
func descendantAttempts(run *runDoc, root seam.OpaqueID) bool {
	seen := map[seam.OpaqueID]bool{}
	queue := []seam.OpaqueID{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range run.Edges {
			if e.Parent != cur || seen[e.Child] {
				continue
			}
			seen[e.Child] = true
			if t := run.task(e.Child); t != nil && len(t.Attempts) > 0 {
				return true
			}
			queue = append(queue, e.Child)
		}
	}
	return false
}
