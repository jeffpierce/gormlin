package dag

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadWorkerRosterRun resolves a retained DAG parent after the active producer
// lookup misses. It proves placement and owner without opening an execution
// capability for a run that has left the active registry.
func (s *Store) ReadWorkerRosterRun(ctx context.Context, wanted seam.WorkProducerIdentity) (seam.WorkerRosterRunStatus, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	jobs, err := s.jobs()
	if err != nil {
		return "", err
	}
	job, archived, err := jobs.ReadRetainedKindExact(kindDAG, string(wanted.ResourceID))
	if err == jobfiles.ErrRetainedEnvelopeMissing {
		return seam.WorkerRosterRunGone, nil
	}
	if err != nil {
		return "", err
	}
	run, err := decodeRun(job)
	if err != nil {
		return "", err
	}
	if producerIdentityForRun(run).identity != wanted {
		return "", fmt.Errorf("retained DAG run does not match the saved producer identity")
	}
	if archived {
		return seam.WorkerRosterRunArchived, nil
	}
	// An unarchive may publish the active file after the producer lookup missed.
	return "", nil
}
