package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedCloseoutResults lists the completed results of operation in the
// retained child job files. A result row written twice is read as the one row
// it records; a file the app cannot read is a real failure with its cause.
func (s *Store) retainedCloseoutResults(ctx context.Context, operation seam.OpaqueID) ([]seam.ChildResultObservation, error) {
	jobs, err := s.homes.Jobs.ListRetainedStrict(childJobKind)
	if err != nil {
		return nil, fmt.Errorf("read retained child assignments: %w", err)
	}
	var matches []seam.ChildResultObservation
	for _, job := range jobs {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		var rec childOriginRecord
		if err = json.Unmarshal(job.Body, &rec); err != nil {
			return nil, fmt.Errorf("read retained child assignment %s: %w", job.ID, err)
		}
		// A result written twice is read as the one result it records.
		rec.collapseResultRows()
		for _, obs := range rec.Results {
			if obs.Source.OperationID == operation && obs.Outcome == seam.OutcomeCompleted {
				matches = append(matches, obs)
			}
		}
	}
	return matches, nil
}
