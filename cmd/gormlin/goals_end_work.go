package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func goalEndCommandID(parts ...string) seam.OpaqueID {
	key, _ := json.Marshal(parts)
	sum := sha256.Sum256(key)
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}

// goalChildJobCanceller cancels a goal's command job child through the job
// control authority's own cancel path, as the host principal. The command id is
// stable per goal, job and cause, so a repeated stop replays the same cancel.
func goalChildJobCanceller(jobs *jobcontrol.Authority, endpoint seam.SurfaceEndpoint) goalruntime.ChildJobCanceller {
	return func(ctx context.Context, goal seam.OpaqueID, job seam.JobTarget, cause string) error {
		_, err := jobs.Cancel(ctx, seam.JobCancelCommand{JobTarget: job,
			CommandID: goalEndCommandID("gormlin.goal.end-job.v1", string(goal), string(job.JobID), cause),
			Actor:     seam.JobControlActor{Endpoint: endpoint}})
		return err
	}
}

// goalDAGRunStopper stops a Jobs run the goal started with the run's own Stop. Stop takes the run id alone;\n// a run already stopping or over answers already_stopping or already_terminal, which is success.
func goalDAGRunStopper(dag *dagcontrol.Service, endpoint seam.SurfaceEndpoint) goalruntime.DAGRunStopper {
	return func(ctx context.Context, goal seam.OpaqueID, run seam.GoalDAGRunObservation, cause string) error {
		_, err := dag.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: endpoint, Action: seam.DAGActionStopRun, RunID: run.RunID,
			CommandID: goalEndCommandID("gormlin.goal.end-run.v1", string(goal), string(run.RunID), cause)})
		return err
	}
}
