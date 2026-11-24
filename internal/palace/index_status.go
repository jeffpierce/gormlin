package palace

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func indexRunWire(run indexRun) seam.PalaceIndexRun { return indexRunWireAt(run, 0) }

func indexRunWireAt(run indexRun, offset int) seam.PalaceIndexRun {
	issues := sortIndexIssues(run.Issues)
	if offset < 0 {
		offset = 0
	}
	start := offset
	if start > len(issues) {
		start = len(issues)
	}
	end := start + 20
	if end > len(issues) {
		end = len(issues)
	}
	out := make([]seam.PalaceIndexIssue, 0, end-start)
	for _, issue := range issues[start:end] {
		out = append(out, seam.PalaceIndexIssue{MemoryID: issue.MemoryID, State: issue.State, Code: issue.Code, Message: issue.Message})
	}
	return seam.PalaceIndexRun{RunID: run.RunID, Database: run.Database, Revision: run.Revision, Attempt: run.Attempt, State: seam.PalaceIndexState(run.State),
		Mode: seam.PalaceIndexMode(run.Mode), Archive: seam.PalaceArchive(run.Archive), Profile: run.Profile, CreatedAt: run.CreatedAt, UpdatedAt: run.UpdatedAt,
		Total: run.Total, Pending: run.Pending, Succeeded: run.Succeeded, Failed: run.Failed, Stale: run.Stale, Deleted: run.Deleted,
		Preparing: run.PreparationOnly, CurrentMemoryID: run.CurrentMemoryID, LastError: run.LastError, IssueTotal: len(issues), IssueOffset: offset, Issues: out}
}

func (s *IndexService) ReadIndex(ctx context.Context, in seam.PalaceIndexQuery) (seam.PalaceIndexStatus, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexStatus{}, err
	}
	if strings.TrimSpace(in.Database) == "" || !validName(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase || !utf8.ValidString(in.Database) || in.IssueOffset < 0 || len([]byte(in.RunID)) > maxMemoryCommandID || !utf8.ValidString(in.RunID) {
		return seam.PalaceIndexStatus{}, indexError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The index status request is invalid.", "invalid_query")
	}
	if s == nil || s.store == nil {
		return seam.PalaceIndexStatus{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace index service is unavailable.", "store_unavailable")
	}
	if preparing, ok := s.preparationStatus(in.Database, in.RunID); ok {
		return seam.PalaceIndexStatus{Database: in.Database, Run: &preparing}, nil
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceIndexStatus{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if in.RunID == "" {
		var latest *indexRun
		for _, candidate := range engine.IndexRuns {
			if candidate.Database != in.Database {
				continue
			}
			if latest == nil || candidate.CreatedAt > latest.CreatedAt || (candidate.CreatedAt == latest.CreatedAt && candidate.RunID > latest.RunID) {
				copy := cloneIndexRun(candidate)
				latest = &copy
			}
		}
		if latest == nil {
			return seam.PalaceIndexStatus{Database: in.Database}, nil
		}
		var err error
		*latest, err = s.reconcileMissingOwnerLocked(in.Database, engine, *latest)
		if err != nil {
			return seam.PalaceIndexStatus{}, err
		}
		return seam.PalaceIndexStatus{Database: in.Database, Run: ptrIndexRun(indexRunWireAt(*latest, in.IssueOffset))}, nil
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.Database != in.Database {
		return seam.PalaceIndexStatus{}, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryExplicitPolicyOnly, "The requested index run is unavailable.", "run_not_found")
	}
	run, err = s.reconcileMissingOwnerLocked(in.Database, engine, run)
	if err != nil {
		return seam.PalaceIndexStatus{}, err
	}
	return seam.PalaceIndexStatus{Database: in.Database, Run: ptrIndexRun(indexRunWireAt(run, in.IssueOffset))}, nil
}

func ptrIndexRun(run seam.PalaceIndexRun) *seam.PalaceIndexRun { return &run }

// Commands reconcile owner loss too; they do not depend on a prior UI read.
func (s *IndexService) reconcileDatabase(database string) error {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		if _, known := s.store.catalog[database]; known {
			s.markUnresolvedDatabase(database)
		}
		return indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetrySafeAfterBackoff, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	for _, id := range latestRunIDs(engine.IndexRuns) {
		if _, err := s.reconcileMissingOwnerLocked(database, engine, engine.IndexRuns[id]); err != nil {
			return err
		}
		engine = s.store.engines[database]
	}
	s.clearUnresolvedDatabase(database)
	return nil
}

func latestRunIDs(runs map[string]indexRun) []string {
	ids := make([]string, 0, len(runs))
	for id := range runs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (s *IndexService) reconcileMissingOwnerLocked(database string, engine *snapshotData, run indexRun) (indexRun, error) {
	if run.State == indexStateInterrupted {
		if failure := s.runtimeFailure(database, run.RunID); failure != "" {
			run.LastError = failure
		}
		return run, nil
	}
	if !stateIsLive(run.State) || s.hasActiveRun(database, run.RunID) {
		return run, nil
	}
	runtimeFailure := s.runtimeFailure(database, run.RunID)
	if runtimeFailure == "" {
		runtimeFailure = "The previous index owner ended before this run settled."
	}
	candidate := cloneSnapshot(engine)
	current := candidate.IndexRuns[run.RunID]
	markIndexOwnerLost(&current)
	if current.State == indexStateInterrupted {
		current.LastError = runtimeFailure
	}
	current.CurrentMemoryID = 0
	current.Revision++
	candidate.IndexRuns[run.RunID] = current
	s.store.engines[database] = candidate
	if err := s.store.saveSnapshotLocked(database); err != nil {
		delete(s.store.engines, database)
		s.markUnresolvedDatabase(database)
		s.store.semanticDiagnostic("error", "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "run_id", run.RunID, "database", database, "outcome", "owner_loss_reconcile_failed", "cause", "snapshot_save_failed")
		return run, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetrySafeAfterBackoff, "The index run owner-loss state could not be persisted.", "snapshot_save_failed")
	}
	s.mu.Lock()
	delete(s.runtimeErrors, indexRuntimeKey(database, run.RunID))
	s.mu.Unlock()
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "run_id", run.RunID, "database", database, "outcome", "owner_loss_reconciled", "cause", "owner_unavailable")
	return current, nil
}

func (s *IndexService) hasActiveRun(database, runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	handle, ok := s.active[database]
	return ok && handle != nil && handle.runID == runID
}
