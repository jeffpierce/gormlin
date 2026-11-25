package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// currentIndexRunID resolves a stop or resume sent without run_id: the run
// still preparing, else the database's newest saved run by run sequence.
func (s *IndexService) currentIndexRunID(database, action string) (string, error) {
	if preparing, ok := s.preparationStatus(database, ""); ok {
		s.store.semanticDiagnostic("info", "palace index latest run picked", "action", "index_latest_run", "purpose", "control_"+action,
			"database", database, "run_id", preparing.RunID, "order_basis", "preparing", "state", preparing.State)
		return preparing.RunID, nil
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		s.store.mu.Unlock()
		return "", indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetrySafeAfterBackoff, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	run, basis, candidates, found := latestIndexRun(engine, database)
	s.store.mu.Unlock()
	if !found {
		s.indexDiagnostic("info", "", database, "refused", "no_index_run")
		return "", indexError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryNever, "This database has no index run to stop or resume.", "no_index_run")
	}
	s.logLatestRunPick("info", "control_"+action, database, run, basis, candidates)
	return run.RunID, nil
}

// controlUnchangedRun answers a stop of a run that is not live, or a resume of a
// live one, with the run as it is. Nothing is written.
func (s *IndexService) controlUnchangedRun(in seam.PalaceIndexControl, writer seam.WriterStamp, run indexRun, cause string) seam.PalaceIndexRun {
	if run.State == indexStateInterrupted {
		if failure := s.runtimeFailure(in.Database, run.RunID); failure != "" {
			run.LastError = failure
		}
	}
	s.store.semanticDiagnostic("info", "palace index maintenance", "action", "index_control", "control", in.Action,
		"command_id", in.CommandID, "run_id", run.RunID, "database", in.Database, "writer_kind", writer.Kind,
		"principal", receiptPrincipal(writer), "operation_id", writer.OperationID, "state", run.State, "attempt", run.Attempt,
		"revision", run.Revision, "outcome", "unchanged", "cause", cause)
	return indexRunWire(run)
}

// controlUnchanged answers a resume of the run that already owns this
// database's worker with its current status.
func (s *IndexService) controlUnchanged(ctx context.Context, in seam.PalaceIndexControl, cause string) (seam.PalaceIndexRun, error) {
	status, err := s.ReadIndex(ctx, seam.PalaceIndexQuery{Database: in.Database, RunID: in.RunID})
	if err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if status.Run == nil {
		return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryExplicitPolicyOnly, "The requested index run is unavailable.", "run_not_found")
	}
	s.store.semanticDiagnostic("info", "palace index maintenance", "action", "index_control", "control", in.Action,
		"command_id", in.CommandID, "run_id", in.RunID, "database", in.Database, "state", status.Run.State,
		"attempt", status.Run.Attempt, "revision", status.Run.Revision, "outcome", "unchanged", "cause", cause)
	return *status.Run, nil
}
