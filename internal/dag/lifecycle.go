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
func (s *Store) JobDropped(id string, deleted bool) error {
	notify, err := s.JobDroppedDeferred(id, deleted)
	if notify != nil {
		notify()
	}
	return err
}

// JobDroppedDeferred updates the projection now and returns its diagnostic
// for the lifecycle owner to publish after all placement locks are released.
func (s *Store) JobDroppedDeferred(id string, _ bool) (func(), error) {
	rl := s.runLock(seam.OpaqueID(id)) // a write in flight for this run finishes first
	rl.Lock()
	defer rl.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.reg.runs[seam.OpaqueID(id)]; !ok {
		return nil, nil
	}
	delete(s.reg.runs, seam.OpaqueID(id))
	s.reg.catalog++
	return func() { s.log.Info("dag run dropped from registry", "module", "dag", "run_id", id) }, nil
}

// JobRestored picks an unarchived run back up. Before the registry's first
// load there is nothing to add: the load reads the jobs home itself.
func (s *Store) JobRestored(job jobfiles.Job) error {
	notify, err := s.JobRestoredDeferred(job)
	if notify != nil {
		notify()
	}
	return err
}

// JobRestoredDeferred leaves its diagnostic to the outer lifecycle owner.
func (s *Store) JobRestoredDeferred(job jobfiles.Job) (func(), error) {
	rl := s.runLock(seam.OpaqueID(job.ID))
	rl.Lock()
	defer rl.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.reg.loaded {
		return nil, nil
	}
	var r runDoc
	if err := json.Unmarshal(job.Body, &r); err != nil || r.RunID == "" {
		return nil, fmt.Errorf("run file %s is unreadable: %v", job.ID, err)
	}
	s.reg.runs[r.RunID] = &r
	s.reg.catalog++
	return func() {
		s.log.Info("dag run restored to registry", "module", "dag", "run_id", r.RunID, "state", r.State)
	}, nil
}
