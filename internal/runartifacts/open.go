package runartifacts

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) OpenRunArtifact(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunArtifactsOpenCommand) (seam.RunArtifactsOpenReceipt, error) {
	if s == nil || s.mem == nil || command.CommandID == "" || command.RunID == "" || command.SnapshotID == "" || command.ArtifactID == "" || command.SourceID == "" || (command.Action != "open" && command.Action != "diff") {
		return seam.RunArtifactsOpenReceipt{}, artifactError("open_shape", "The run artifact action is incomplete or unsupported.")
	}
	config := EditorConfig{}
	if command.Action == "open" && s.editor != nil {
		config = s.editor()
	}
	prepared, ref, action, err := s.prepareOpen(ctx, endpoint, command, config)
	if err != nil || prepared.State != "launching" {
		return prepared, err
	}
	if command.Action == "diff" {
		prepared, err = s.loadDiff(ctx, endpoint, action, prepared)
	} else {
		prepared, err = s.launchEditor(ctx, action, ref, config, prepared)
	}
	if err != nil {
		prepared.State, prepared.ErrorCode = "failed", "artifact_action_failed"
	}
	s.mem.finishOpen(endpoint.PrincipalID, prepared.CommandID, prepared)
	s.log.InfoContext(ctx, "run artifact action finished", "run_id", command.RunID, "command_id", command.CommandID, "action", command.Action, "state", prepared.State, "error_code", prepared.ErrorCode)
	return prepared, nil
}

func (s *Store) prepareOpen(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunArtifactsOpenCommand, config EditorConfig) (seam.RunArtifactsOpenReceipt, objects.Ref, *seam.RunArtifactAction, error) {
	receipt := seam.RunArtifactsOpenReceipt{CommandID: command.CommandID, RunID: command.RunID, ArtifactID: command.ArtifactID, SourceID: command.SourceID, LocationID: command.LocationID}
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
			return receipt, objects.Ref{}, nil, err
		}
	}
	snap, ok := s.mem.snapshot(command.SnapshotID, command.RunID)
	if !ok {
		s.log.WarnContext(ctx, "run artifact action refused", "run_id", command.RunID, "snapshot_id", command.SnapshotID, "decision", "snapshot_unavailable")
		return receipt, objects.Ref{}, nil, artifactError("snapshot_unavailable", "The selected snapshot is no longer available; query the run again.")
	}
	if snap.Principal != endpoint.PrincipalID {
		return receipt, objects.Ref{}, nil, artifactError("open_principal", "The selected artifact snapshot belongs to another principal.")
	}
	var file seam.RunArtifactFile
	found := false
	for _, entry := range snap.Snapshot.Files {
		if entry.ArtifactID == command.ArtifactID {
			file, found = entry, true
			break
		}
	}
	if !found {
		return receipt, objects.Ref{}, nil, artifactError("open_stale_action", "The selected artifact is not in this exact snapshot.")
	}
	if file.Action == nil || file.Action.SourceID != command.SourceID || file.Action.Kind != command.Action || (file.Action.VersionID != "" && file.Action.VersionID != command.VersionID) || (file.Action.LocationID != "" && file.Action.LocationID != command.LocationID) {
		return receipt, objects.Ref{}, nil, artifactError("open_stale_action", "The selected artifact action no longer matches this exact snapshot source.")
	}
	action := file.Action
	if action.Path == "" {
		action.Path = file.Path
	}
	var ref objects.Ref
	if command.Action == "open" {
		var err error
		ref, err = s.sourceObject(ctx, snap.Principal, command.RunID, command.SnapshotID, action)
		if err != nil {
			return receipt, ref, nil, err
		}
	}
	receipt.State = "launching"
	s.mem.addOpen(&openRecord{Principal: endpoint.PrincipalID, Run: command.RunID, Snapshot: command.SnapshotID, Artifact: command.ArtifactID,
		Source: command.SourceID, CommandID: command.CommandID, ConfigRevision: config.Revision, State: "launching", Receipt: receipt, Created: time.Now().UTC()})
	return receipt, ref, action, nil
}

func (s *Store) loadDiff(ctx context.Context, endpoint seam.SurfaceEndpoint, action *seam.RunArtifactAction, receipt seam.RunArtifactsOpenReceipt) (seam.RunArtifactsOpenReceipt, error) {
	if s.review == nil || action.ProposalID == "" || action.Revision < 1 || action.Digest == "" || action.Path == "" {
		return receipt, artifactError("review_action_unavailable", "The exact retained proposal diff action is unavailable.")
	}
	result, err := s.review.Query(ctx, endpoint, seam.ReviewQuery{Action: "file", ProposalID: action.ProposalID, Path: action.Path, LocationID: action.LocationID})
	if err != nil {
		return receipt, err
	}
	if result.Diff == nil || result.Proposal == nil || result.Proposal.ID != action.ProposalID || result.Proposal.Revision != action.Revision || result.Proposal.Digest != action.Digest {
		return receipt, artifactError("review_diff_stale", "The exact proposal diff no longer matches this artifact action.")
	}
	receipt.Effect, receipt.State, receipt.ProposalID, receipt.Revision, receipt.Digest, receipt.Path, receipt.LocationID, receipt.Diff = "review_diff_loaded", "loaded", action.ProposalID, action.Revision, action.Digest, action.Path, action.LocationID, result.Diff
	return receipt, nil
}

func (s *Store) launchEditor(ctx context.Context, action *seam.RunArtifactAction, ref objects.Ref, config EditorConfig, receipt seam.RunArtifactsOpenReceipt) (seam.RunArtifactsOpenReceipt, error) {
	name := filepath.Base(filepath.FromSlash(action.Path))
	path, err := s.materializeObject(ctx, ref, name)
	if err != nil {
		return receipt, err
	}
	if !filepath.IsAbs(config.Executable) {
		return receipt, artifactError("editor_unconfigured", "Configure an absolute editor executable before opening a retained artifact.")
	}
	process := procspawn.Command(config.Executable, append(append([]string(nil), config.Arguments...), path)...)
	if err = process.Start(); err != nil {
		return receipt, err
	}
	_ = process.Process.Release()
	receipt.Effect, receipt.State, receipt.Path = "editor_launched", "launched", path
	s.log.InfoContext(ctx, "run artifact editor launched", "receipt", true, "run_id", receipt.RunID, "artifact_id", receipt.ArtifactID, "source_id", receipt.SourceID, "effect", receipt.Effect)
	return receipt, nil
}

func uncertainReceipt(receipt seam.RunArtifactsOpenReceipt) seam.RunArtifactsOpenReceipt {
	receipt.State, receipt.Effect, receipt.ErrorCode = "uncertain", "external_effect_unconfirmed", "action_outcome_uncertain"
	return receipt
}

func nowText() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Store) sourceObject(ctx context.Context, principal, runID, snapshotID seam.OpaqueID, action *seam.RunArtifactAction) (objects.Ref, error) {
	if v, ok := s.mem.version(principal, runID, action.VersionID); ok {
		return objects.Ref{Digest: v.Digest, MediaType: v.Media, Size: v.Size}, nil
	}
	if action.ProposalID != "" {
		if ref, reviewErr := s.reviewVersionObject(ctx, snapshotID, action); reviewErr == nil {
			return ref, nil
		} else if !errors.Is(reviewErr, errUnretained) {
			return objects.Ref{}, reviewErr
		}
	}
	// SourceID is the exact immutable export version. ArtifactID is the stable
	// logical file identity and can intentionally span multiple transcript versions.
	if e, ok := s.mem.exportBySource(principal, runID, action.SourceID); ok {
		return objects.Ref{Digest: e.Digest, MediaType: e.Media, Size: e.Size}, nil
	}
	rows, err := s.sources.LogExports(ctx, string(principal), runID)
	if err != nil {
		return objects.Ref{}, err
	}
	for _, row := range rows {
		if row.ReceiptID == string(action.SourceID) {
			return objects.Ref{Digest: row.Digest, MediaType: row.MediaType, Size: row.Size}, nil
		}
	}
	return objects.Ref{}, artifactError("evidence_source_missing", "The exact retained evidence version is no longer available.")
}
