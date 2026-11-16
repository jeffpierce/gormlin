package dagcontrol

import "github.com/jeffpierce/gormlin/internal/seam"

// A finished run has nothing left to recover, reconcile or start. Once a pass
// over it has succeeded, the run is left alone for as long as its record does
// not change; anything that does change it (a late result, a ruling, a
// control) moves its revision and the next pass visits it again. An idle
// application therefore does no work for the runs it has finished.

func finishedRun(state seam.DAGTaskState) bool {
	switch string(state) {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}

// settledRun reports whether a finished run was already passed at this revision.
func (s *Service) settledRun(run seam.DAGRunSummary) bool {
	revision, passed := s.settled[run.RunID]
	return passed && revision == run.Revision && finishedRun(run.State)
}

// noteSettled records a successful pass over a finished run; a run that is
// not finished is forgotten, so it is passed on every tick as before.
func (s *Service) noteSettled(run seam.DAGRunSummary) {
	if !finishedRun(run.State) {
		delete(s.settled, run.RunID)
		return
	}
	if s.settled == nil {
		s.settled = make(map[seam.OpaqueID]int64)
	}
	if _, known := s.settled[run.RunID]; !known {
		s.cfg.Logger.Info("DAG finished run settled", "receipt", true, "run_id", run.RunID, "state", run.State, "revision", run.Revision,
			"effect", "not visited again until its record changes")
	}
	s.settled[run.RunID] = run.Revision
}
