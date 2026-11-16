package palace

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A stop already accepted by the prior owner is not an invitation to resume.
// Other live states were interrupted by owner loss and remain resumable.
func markIndexOwnerLost(run *indexRun) {
	if run.State == indexStateStopping {
		run.State, run.LastError = indexStateStopped, "The previous owner ended after Stop was requested."
	} else {
		run.State, run.LastError = indexStateInterrupted, "The previous index owner ended before this run settled."
	}
	run.UpdatedAt = indexNow()
}

// reconcileOwnerLoss settles every run a previous owner left live, at boot and
// before any page exists.
func (s *IndexService) reconcileOwnerLoss() {
	if s == nil || s.store == nil {
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for database := range s.store.catalog {
		engine, err := s.store.readExistingEngineLocked(database)
		if err != nil {
			s.markUnresolvedDatabase(database)
			continue
		}
		changed := false
		candidate := cloneSnapshot(engine)
		for id, run := range candidate.IndexRuns {
			if !stateIsLive(run.State) {
				continue
			}
			markIndexOwnerLost(&run)
			run.Revision++
			run.CurrentMemoryID = 0
			candidate.IndexRuns[id] = run
			changed = true
		}
		if changed {
			s.store.engines[database] = candidate
			saveErr := s.store.saveSnapshotLocked(database)
			if saveErr != nil {
				delete(s.store.engines, database)
				s.markUnresolvedDatabase(database)
				s.store.semanticDiagnostic("error", "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "database", database, "outcome", "owner_loss_reconcile_failed", "cause", "snapshot_save_failed")
			} else {
				s.clearUnresolvedDatabase(database)
				s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "database", database, "outcome", "owner_loss_reconciled", "cause", "owner_unavailable")
			}
		} else {
			s.clearUnresolvedDatabase(database)
		}
	}
}

// resumeInterrupted resumes only the latest run in each database. A newer run
// represents later operator intent and must not resurrect an older run.
// ControlIndex persists the new attempt before launching the captured-profile
// worker; it does not run a provider call on this startup goroutine.
func (s *IndexService) resumeInterrupted() {
	if s == nil || s.store == nil {
		return
	}
	s.store.mu.RLock()
	latest := make([]indexRun, 0, len(s.store.catalog))
	for database := range s.store.catalog {
		engine := s.store.engines[database]
		if engine == nil {
			continue
		}
		var selected *indexRun
		for _, run := range engine.IndexRuns {
			if run.Database != database {
				continue
			}
			if selected == nil || run.CreatedAt > selected.CreatedAt || (run.CreatedAt == selected.CreatedAt && run.RunID > selected.RunID) {
				copy := run
				selected = &copy
			}
		}
		if selected != nil && selected.State == indexStateInterrupted {
			latest = append(latest, *selected)
		}
	}
	s.store.mu.RUnlock()
	sort.Slice(latest, func(i, j int) bool { return latest[i].Database < latest[j].Database })
	for _, run := range latest {
		if s.ctx.Err() != nil {
			return
		}
		if run.Profile.Model == "" || run.Profile.ModelDigest == "" || run.Profile.InputScheme == "" || run.Profile.Dimensions < 1 {
			s.reportAutoResumeFailure(run, "captured_profile_unavailable")
			continue
		}
		_, err := s.ControlIndex(workerContext(s.ctx, WriterKindIndexWorker, run.RunID), seam.PalaceIndexControl{
			CommandID: "index-auto-resume-" + string(seam.NewOpaqueID()), Database: run.Database,
			RunID: run.RunID, ExpectedAttempt: run.Attempt, Action: "resume"})
		if err != nil && s.ctx.Err() == nil {
			s.reportAutoResumeFailure(run, errorCause(err))
		}
	}
}

func (s *IndexService) reportAutoResumeFailure(run indexRun, cause string) {
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(run.Database)
	if err == nil {
		current, ok := engine.IndexRuns[run.RunID]
		if ok && current.State == indexStateInterrupted {
			candidate := cloneSnapshot(engine)
			current.LastError = "Automatic resume could not start. Use Resume unfinished to retry."
			current.UpdatedAt, current.Revision = indexNow(), current.Revision+1
			candidate.IndexRuns[run.RunID] = current
			s.store.engines[run.Database] = candidate
			err = s.store.saveSnapshotLocked(run.Database)
			if err != nil {
				delete(s.store.engines, run.Database)
			}
		}
	}
	s.store.mu.Unlock()
	if err != nil {
		s.markRuntimeFailure(run.Database, run.RunID, "Automatic index resume could not save its failure state.")
	} else {
		s.changed(run.Database)
	}
	s.indexDiagnostic("error", run.RunID, run.Database, "automatic_resume_failed", cause)
}
