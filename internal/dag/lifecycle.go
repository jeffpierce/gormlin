package dag

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KindDAG is the jobs-home kind this package owns, for the lifecycle owner table.
const KindDAG = kindDAG

// JobDropped forgets a run that was archived or deleted, so no list or lookup
// serves it any more.
func (s *Store) JobDropped(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.reg.runs[seam.OpaqueID(id)]; !ok {
		return
	}
	delete(s.reg.runs, seam.OpaqueID(id))
	s.reg.catalog++
	s.log.Info("dag run dropped from registry", "module", "dag", "run_id", id)
}

// JobRestored picks an unarchived run back up. Before the registry's first
// load there is nothing to add: the load reads the jobs home itself.
func (s *Store) JobRestored(job jobfiles.Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.reg.loaded {
		return nil
	}
	var r runDoc
	if err := json.Unmarshal(job.Body, &r); err != nil || r.RunID == "" {
		return fmt.Errorf("run file %s is unreadable: %v", job.ID, err)
	}
	s.reg.runs[r.RunID] = &r
	s.reg.catalog++
	s.log.Info("dag run restored to registry", "module", "dag", "run_id", r.RunID, "state", r.State)
	return nil
}
