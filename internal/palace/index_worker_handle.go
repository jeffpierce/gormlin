package palace

// index_worker_handle.go — the worker's run read and handle release, split
// from index_worker.go for the 300-line file limit.

import "errors"

// loadRun returns the worker's own copy of the run. The copy is made after
// the Store lock is released: the published run is never written
// (engine_published.go), so copying its targets need not hold every other
// Palace caller.
func (s *IndexService) loadRun(database, runID string) (indexRun, error) {
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(database)
	var run indexRun
	ok := false
	if err == nil {
		run, ok = engine.IndexRuns[runID]
	}
	s.store.mu.Unlock()
	if err != nil {
		return indexRun{}, err
	}
	if !ok {
		return indexRun{}, errors.New("index run unavailable")
	}
	return cloneIndexRun(run), nil
}

func (s *IndexService) releaseHandle(database string, handle *indexWorkerHandle) {
	released := false
	s.mu.Lock()
	if current, ok := s.active[database]; ok && current == handle {
		delete(s.active, database)
		released = true
	}
	s.mu.Unlock()
	if released {
		s.changed(database)
	}
	s.wakeAuto(database)
}
