package dagcontrol

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	return passed && revision == run.Revision && finishedRun(run.State) && !s.owesNotice(run.RunID)
}

// deliverParentNotices tries again what the run still owes its parent
// (internal/dag/hold_wake.go). It is no stage of the pass: a refused notice
// holds no work back. After a refusal the run has a retry of its own, at a
// growing delay, and passes before that leave the notice alone: a try writes to
// the parent's conversation, which wakes the next pass.
func (s *Service) deliverParentNotices(pass context.Context, run seam.OpaqueID) {
	owed := s.noticesOwed[run]
	if owed.until.After(time.Now()) {
		return
	}
	ctx, cancel := context.WithTimeout(pass, runPassBudget)
	defer cancel()
	err := s.cfg.Store.DeliverParentNotices(ctx, run)
	delete(s.noMain, run)
	if errors.Is(err, dag.ErrParentHasNoMain) {
		// A final answer: no retry, and a finished run settles. tellNewMains
		// brings the run back if its agent gets a Main.
		if s.noMain == nil {
			s.noMain = make(map[seam.OpaqueID]struct{})
		}
		s.noMain[run] = struct{}{}
		err = nil
	}
	if err == nil {
		delete(s.noticesOwed, run)
		return
	}
	if s.ctx.Err() != nil {
		return // the next start passes every run once
	}
	owed.arm()
	if s.noticesOwed == nil {
		s.noticesOwed = make(map[seam.OpaqueID]retry)
	}
	s.noticesOwed[run] = owed
	s.cfg.Logger.Info("DAG run still owes its parent a notice", "receipt", true, "run_id", run, causeAttr(err), "retry_in", owed.delay.String())
}

// tellNewMains runs at the start of a pass. When an agent that had no Main got
// one, the runs that found nobody to tell are passed again, once.
func (s *Service) tellNewMains() {
	if !s.mainAppeared.Swap(false) || len(s.noMain) == 0 {
		return
	}
	if s.noticesOwed == nil {
		s.noticesOwed = make(map[seam.OpaqueID]retry)
	}
	for run := range s.noMain {
		s.noticesOwed[run] = retry{}
	}
	s.cfg.Logger.Info("DAG notices tried again: an agent got its first Main", "receipt", true, "runs", len(s.noMain))
	clear(s.noMain)
}

// owesNotice reports whether the parent of the run was not told yet.
func (s *Service) owesNotice(run seam.OpaqueID) bool {
	_, owes := s.noticesOwed[run]
	return owes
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
