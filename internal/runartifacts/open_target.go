package runartifacts

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openTarget finds the artifact the operator clicked. Viewing never refuses
// because the catalog moved on (gormlin:154 S4-21): when the named snapshot is
// gone, or no longer holds that artifact with that exact action, the run's
// current catalog answers and the move is logged (decision=snapshot_moved).
// Only a file the current catalog does not offer for that action is refused.
// Apply-time staleness stays in review (CheckCurrent), not here.
func (s *Store) openTarget(ctx context.Context, command seam.RunArtifactsOpenCommand) (snapshotRecord, seam.RunArtifactFile, error) {
	snap, held := s.mem.snapshot(command.SnapshotID, command.RunID)
	if held {
		if file, ok := findOpenAction(snap.Snapshot.Files, command, true); ok {
			return snap, file, nil
		}
	}
	current, err := s.currentRecord(ctx, command.RunID)
	if err != nil {
		return snapshotRecord{}, seam.RunArtifactFile{}, err
	}
	file, ok := findOpenAction(current.Snapshot.Files, command, false)
	if !ok {
		s.log.InfoContext(ctx, "run artifact action refused", "receipt", true, "run_id", command.RunID, "command_id", command.CommandID, "artifact_id", command.ArtifactID,
			"action", command.Action, "requested_snapshot_id", command.SnapshotID, "requested_snapshot_held", held, "snapshot_id", current.Snapshot.SnapshotID, "decision", "artifact_gone")
		if command.Action == "diff" {
			return snapshotRecord{}, seam.RunArtifactFile{}, artifactError("artifact_gone", "This file no longer has a change to show.")
		}
		return snapshotRecord{}, seam.RunArtifactFile{}, artifactError("artifact_gone", "This file is no longer among the job's files.")
	}
	s.log.InfoContext(ctx, "run artifact snapshot moved", "receipt", true, "run_id", command.RunID, "command_id", command.CommandID, "artifact_id", command.ArtifactID,
		"action", command.Action, "requested_snapshot_id", command.SnapshotID, "requested_snapshot_held", held, "snapshot_id", current.Snapshot.SnapshotID,
		"requested_source_id", command.SourceID, "source_id", file.Action.SourceID, "requested_version_id", command.VersionID, "version_id", file.Action.VersionID, "decision", "snapshot_moved")
	return current, file, nil
}

// findOpenAction finds the artifact with an action of the requested kind.
// exact also requires the same source, version and location as the click.
func findOpenAction(files []seam.RunArtifactFile, command seam.RunArtifactsOpenCommand, exact bool) (seam.RunArtifactFile, bool) {
	for _, file := range files {
		if file.ArtifactID != command.ArtifactID || file.Action == nil || file.Action.Kind != command.Action {
			continue
		}
		a := file.Action
		if exact && (a.SourceID != command.SourceID || (a.VersionID != "" && a.VersionID != command.VersionID) || (a.LocationID != "" && a.LocationID != command.LocationID)) {
			continue
		}
		return file, true
	}
	return seam.RunArtifactFile{}, false
}

// currentRecord is the run's current catalog snapshot with its principal.
func (s *Store) currentRecord(ctx context.Context, runID seam.OpaqueID) (snapshotRecord, error) {
	current, err := s.currentSnapshot(ctx, runID, false)
	if err != nil {
		return snapshotRecord{}, err
	}
	if rec, ok := s.mem.snapshot(current.SnapshotID, runID); ok {
		return rec, nil
	}
	run, err := s.sources.ReadRun(ctx, runID)
	if err != nil {
		return snapshotRecord{}, err
	}
	return snapshotRecord{Principal: seam.OpaqueID(run.Principal), Snapshot: current}, nil
}
