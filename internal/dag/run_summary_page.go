package dag

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// QueryRunSummaries pages the active run catalog without loading the DAG
// registry. Start with (0, "") and pass both next-cursor fields to continue.
// An empty run ID requests an exclusive sequence boundary. Loading can be
// polled with the same cursor. A failed refresh waits for a relevant mutation
// or reopen. Exact detail and control use the run records.
func (s *Store) QueryRunSummaries(ctx context.Context, beforeSequence int64, beforeRunID seam.OpaqueID) (jobfiles.DAGSummaryPage, error) {
	if beforeSequence < 0 || (beforeSequence == 0 && beforeRunID != "") {
		return jobfiles.DAGSummaryPage{}, invalid("query_bounds", "The DAG run cursor is invalid.")
	}
	jobs, err := s.jobs()
	if err != nil {
		return jobfiles.DAGSummaryPage{}, err
	}
	return jobs.ReadDAGSummaryPage(ctx, beforeSequence, beforeRunID, projectRunSummary)
}

func projectRunSummary(job jobfiles.Job) (seam.DAGRunSummary, error) {
	var run runDoc
	if err := json.Unmarshal(job.Body, &run); err != nil {
		return seam.DAGRunSummary{}, err
	}
	if string(run.RunID) != job.ID || run.Sequence <= 0 || run.State == "" {
		return seam.DAGRunSummary{}, errors.New("run identity, sequence or state is invalid")
	}
	// A malformed legacy record is reported as incomplete, not a panic in summarize.
	for _, task := range run.Tasks {
		if task == nil {
			return seam.DAGRunSummary{}, errors.New("run contains a null task")
		}
		for _, attempt := range task.Attempts {
			if attempt == nil {
				return seam.DAGRunSummary{}, errors.New("run contains a null attempt")
			}
		}
	}
	return summarize(&run), nil
}
