package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// errRetrySourceMoved says the task moved between the read that qualified a
// queued Retry and the write that saves it. It never leaves this package.
var errRetrySourceMoved = errors.New("retry source moved before the queue write")

// retryQueuePasses bounds how often one Retry re-reads a task that keeps moving
// under it. Each pass is a fresh read plus one run write; a task that moves on
// every one of them is being driven by something else at that very moment.
const retryQueuePasses = 8

type retrySourceMove struct {
	priorAttemptID, currentAttemptID seam.OpaqueID
	priorState, currentState         string
	stopChanged                      bool
}

// acceptQueuedRetry queues the Retry on the task's current source. When the
// task moved between the qualifying read and the write (an attempt ended, a
// Stop landed, a waiting cause changed), the whole acceptance runs again on a
// fresh read, so every real guard (a live child, a run reopen, a completed
// task) is decided on what the task is now.
func (s *Store) acceptQueuedRetry(ctx context.Context, cmd seam.DAGTaskCommand, begin jobfiles.DAGReplayBegin, request []byte) (seam.DAGMutation, error) {
	for pass := 1; ; pass++ {
		var moved retrySourceMove
		out, err := s.acceptQueuedRetryOnce(ctx, cmd, begin, request, &moved)
		if !errors.Is(err, errRetrySourceMoved) {
			return out, err
		}
		s.replayLog().Info("DAG retry source moved; queuing on the current source", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID,
			"command_id", cmd.CommandID, "prior_attempt_id", moved.priorAttemptID, "current_attempt_id", moved.currentAttemptID,
			"prior_attempt_state", moved.priorState, "current_attempt_state", moved.currentState, "stop_changed", moved.stopChanged, "pass", pass)
		if pass >= retryQueuePasses {
			s.replayLog().Warn("DAG retry not queued: the task kept changing while it was being saved", "module", "dag", "run_id", cmd.RunID,
				"task_id", cmd.TaskID, "command_id", cmd.CommandID, "passes", pass, "cause", "retry_source_changed", "effect", "no retry was queued")
			return seam.DAGMutation{}, queueRetryRefusal(conflict("retry_source_changed", "The task kept changing while the Retry was being saved, so it was not queued. Retry it again."))
		}
		if err := ctx.Err(); err != nil {
			return seam.DAGMutation{}, err
		}
	}
}
