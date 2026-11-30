package palace

// index_worker_handle.go — the worker's run read and handle release, split
// from index_worker.go for the 300-line file limit.

import "errors"

func (s *IndexService) loadRun(database, runID string) (indexRun, error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return indexRun{}, err
	}
	run, ok := engine.IndexRuns[runID]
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
