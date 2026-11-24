package dag

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// QueryRunSummaries pages the active run catalog without loading the DAG
// registry. Pass zero for the first page and NextBeforeSequence for the next.
// On loading or incomplete, retry the same cursor. Exact detail and control
// continue to use the run records.
func (s *Store) QueryRunSummaries(ctx context.Context, beforeSequence int64) (jobfiles.DAGSummaryPage, error) {
	if beforeSequence < 0 {
		return jobfiles.DAGSummaryPage{}, invalid("query_bounds", "The DAG run cursor is invalid.")
	}
	jobs, err := s.jobs()
	if err != nil {
		return jobfiles.DAGSummaryPage{}, err
	}
	return jobs.ReadDAGSummaryPage(ctx, beforeSequence, projectRunSummary)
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
