package dag

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stagedRunRegistry is private until a shared Jobs inventory pin confirms
// that the complete staged inventory is still current. No listener is called
// while staging, and boot repairs are identified but never performed here.
type stagedRunRegistry struct {
	runs        map[seam.OpaqueID]*runDoc
	envelopes   map[seam.OpaqueID]jobfiles.Job
	bootRepairs map[seam.OpaqueID]bool
	stamp       jobfiles.RetainedStamp
}

func stageRunRegistry(ctx context.Context, jobs *jobfiles.Store) (*stagedRunRegistry, error) {
	if ctx == nil || jobs == nil {
		return nil, fmt.Errorf("DAG retained inventory is unavailable")
	}
	stage := &stagedRunRegistry{runs: make(map[seam.OpaqueID]*runDoc), envelopes: make(map[seam.OpaqueID]jobfiles.Job), bootRepairs: make(map[seam.OpaqueID]bool)}
	stamp, _, err := jobs.ScanRetainedHot(ctx, kindDAG, func(entry jobfiles.RetainedEntry) error { // the DAG folder only; archived runs are not staged
		if entry.Problem != "" {
			return fmt.Errorf("the retained Jobs inventory is unavailable: %s", entry.Problem)
		}
		if entry.Archived || entry.Job.Kind != kindDAG {
			return nil
		}
		var run runDoc
		if err := json.Unmarshal(entry.Job.Body, &run); err != nil {
			return fmt.Errorf("read retained DAG run %s: %w", entry.ID, err)
		}
		if err := retainedRunMatchesBoot(entry.Job, &run); err != nil {
			return fmt.Errorf("qualify retained DAG run %s: %w", entry.ID, err)
		}
		if stage.runs[run.RunID] != nil {
			return fmt.Errorf("retained DAG run is duplicated")
		}
		stage.runs[run.RunID], stage.envelopes[run.RunID] = &run, entry.Job
		state := envelopeState(&run)
		if entry.Job.State != state || entry.Job.Cause != runCause(&run, state) {
			stage.bootRepairs[run.RunID] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	stage.stamp = stamp
	return stage, nil
}
