package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TaskTitle returns the title of a task's spec in a run, "" when the run or
// the task is gone. Review attribution reads it to name a proposal's task.
func (s *Store) TaskTitle(_ context.Context, runID, taskID seam.OpaqueID) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return "", err
	}
	r, ok := s.reg.runs[runID]
	if !ok {
		return "", nil
	}
	for _, t := range r.Tasks {
		if t.ID == taskID {
			return t.Spec.Title, nil
		}
	}
	return "", nil
}
