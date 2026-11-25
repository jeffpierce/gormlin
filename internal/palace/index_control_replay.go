package palace

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexControlRecord is a minimal exact request identity in the Palace snapshot.
// The response is the current observation of the saved run, not a stale result.
// Records are keyed by the caller's receipt key (receiptKeyFor), so two callers
// sending one command_id are two commands. CommandID is the caller's own value;
// records saved before it was recorded are keyed by that bare command_id.
// Snapshots written before 2026-11-25 also carry an ExpectedAttempt field; gob
// skips it on decode (the attempt is no longer part of a control's identity).
type indexControlRecord struct {
	Database, RunID, Action string
	CommandID               string
	AppliedAttempt          int
}

// indexControlRecordFor: in.RunID is the resolved run, never empty.
func indexControlRecordFor(in seam.PalaceIndexControl) indexControlRecord {
	return indexControlRecord{Database: in.Database, RunID: in.RunID, Action: string(in.Action), CommandID: in.CommandID}
}

// indexControlCommandID is the command_id a saved control record was sent with.
func indexControlCommandID(key string, record indexControlRecord) string {
	if record.CommandID != "" {
		return record.CommandID
	}
	return key
}

// indexCommandKey is the per-caller identity of one index start or control.
func indexCommandKey(writer seam.WriterStamp, commandID string) string {
	return receiptKeyFor(&writer, commandID)
}

// The store lock is held. key is indexCommandKey for the caller.
func lookupIndexControlLocked(engine *snapshotData, in seam.PalaceIndexControl, key string) (bool, error) {
	for _, run := range engine.IndexRuns {
		if run.CommandKey == key {
			return false, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to a start request.", "index_command_conflict")
		}
	}
	if err := checkLegacyIndexCommandLocked(engine, key, in.CommandID); err != nil {
		return false, err
	}
	if saved, ok := engine.IndexControlReplay[key]; ok {
		if saved.Database != in.Database || saved.RunID != in.RunID || saved.Action != string(in.Action) {
			return false, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to a different request.", "index_control_command_conflict")
		}
		return true, nil
	}
	return false, nil
}

// checkLegacyIndexCommandLocked refuses a command an older receipt may already
// have applied, since it cannot be replayed exactly. A receipt keyed under a
// caller belongs to that caller only; a bare key names no caller and stays
// uncertain for every caller sending that command_id.
func checkLegacyIndexCommandLocked(engine *snapshotData, key, commandID string) error {
	for stored, old := range engine.IndexReceipts {
		bare := !strings.HasPrefix(stored, receiptKeyPrefix)
		if stored == key || (bare && (stored == commandID || old.CommandID == commandID)) {
			return indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryAfterUserAction, "A historical index command cannot be replayed exactly; inspect the run before trying again.", "legacy_index_control_uncertain")
		}
	}
	return nil
}

func (s *IndexService) replayIndexControl(ctx context.Context, in seam.PalaceIndexControl, key string) (seam.PalaceIndexRun, bool, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRun{}, false, err
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetrySafeAfterBackoff, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	matched, err := lookupIndexControlLocked(engine, in, key)
	if err != nil || !matched {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, err
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.Database != in.Database {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The index command was saved but its run is unavailable.", "index_control_run_missing")
	}
	record := engine.IndexControlReplay[key]
	if run.State == indexStateInterrupted {
		if failure := s.runtimeFailure(in.Database, in.RunID); failure != "" {
			run.LastError = failure
		}
	}
	observed := indexRunWire(run)
	s.store.mu.Unlock()
	if in.Action == "stop" && run.State == indexStateStopping && run.Attempt == record.AppliedAttempt {
		s.cancelRun(in.Database, in.RunID, record.AppliedAttempt)
	}
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true, "action", "index_control", "command_id", in.CommandID, "run_id", in.RunID, "database", in.Database, "outcome", "replayed_observation", "state", run.State)
	return observed, true, nil
}

func (s *IndexService) controlReplayAfterUnlock(ctx context.Context, in seam.PalaceIndexControl, key string) (seam.PalaceIndexRun, error) {
	run, found, err := s.replayIndexControl(ctx, in, key)
	if err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if !found {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The saved index command is unavailable.", "index_control_unavailable")
	}
	return run, nil
}
