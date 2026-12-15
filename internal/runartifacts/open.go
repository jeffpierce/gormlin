package runartifacts

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"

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
		prepared = failedActionReceipt(prepared, err)
	}
	s.mem.finishOpen(endpoint.PrincipalID, prepared.CommandID, prepared)
	s.openChanged(command.RunID)
	s.log.InfoContext(ctx, "run artifact action finished", "run_id", command.RunID, "command_id", command.CommandID, "action", command.Action, "state", prepared.State, "error_code", prepared.ErrorCode, "source_id", command.SourceID, "artifact_id", command.ArtifactID, "error_message", prepared.ErrorMessage, "remedy", prepared.ErrorRemedy)
	return prepared, nil
}

func (s *Store) prepareOpen(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunArtifactsOpenCommand, config EditorConfig) (seam.RunArtifactsOpenReceipt, objects.Ref, *seam.RunArtifactAction, error) {
	receipt := seam.RunArtifactsOpenReceipt{CommandID: command.CommandID, RunID: command.RunID, ArtifactID: command.ArtifactID, SourceID: command.SourceID, LocationID: command.LocationID}
	snap, file, err := s.openTarget(ctx, command)
	if err != nil {
		return receipt, objects.Ref{}, nil, err
	}
	action := file.Action
	if action.Path == "" {
		action.Path = file.Path
	}
	snapshotID := snap.Snapshot.SnapshotID
	if action.SourceID != command.SourceID {
		if command.TranscriptOffset != nil || command.OutputCursor != nil {
			return receipt, objects.Ref{}, nil, artifactError("evidence_cursor", "This page belongs to a different evidence source.")
		}
		receipt.SourceID, receipt.LocationID = action.SourceID, action.LocationID
	}
	var ref objects.Ref
	if command.Action == "open" {
		if rec, ok := s.mem.exportBySource(snap.Principal, command.RunID, action.SourceID); ok && rec.Referenced {
			if endpoint.PrincipalID == "" || endpoint.PrincipalID != snap.Principal || endpoint.PrincipalID != rec.Principal {
				return receipt, ref, nil, artifactError("evidence_scope", "The evidence does not belong to this endpoint.")
			}
			return s.openEvidenceReference(ctx, command, rec, receipt), ref, nil, nil
		}
		if command.TranscriptOffset != nil || command.OutputCursor != nil {
			return receipt, ref, nil, artifactError("evidence_cursor", "Only an original evidence reference can be paged.")
		}
		ref, err = s.sourceObject(ctx, snap.Principal, command.RunID, snapshotID, action)
		if err != nil {
			return receipt, ref, nil, err
		}
	}
	receipt.State = "launching"
	s.mem.addOpen(&openRecord{Principal: endpoint.PrincipalID, Run: command.RunID, Snapshot: snapshotID, Artifact: command.ArtifactID,
		Source: receipt.SourceID, CommandID: command.CommandID, ConfigRevision: config.Revision, State: "launching", Receipt: receipt, Created: time.Now().UTC()})
	s.openChanged(command.RunID)
	return receipt, ref, action, nil
}

func (s *Store) loadDiff(ctx context.Context, endpoint seam.SurfaceEndpoint, action *seam.RunArtifactAction, receipt seam.RunArtifactsOpenReceipt) (seam.RunArtifactsOpenReceipt, error) {
	if s.review == nil || action.ProposalID == "" || action.Revision < 1 || action.Digest == "" || action.Path == "" {
		return receipt, artifactError("review_action_unavailable", "The exact retained proposal diff action is unavailable.")
	}
	// The receipt carries the diff's first page, never every row (one reply has
	// to fit one shell message); the review pane reads further pages itself.
	result, err := s.review.Query(ctx, endpoint, seam.ReviewQuery{Action: "file", ProposalID: action.ProposalID, Path: action.Path, LocationID: action.LocationID})
	if err != nil {
		return receipt, err
	}
	if result.Diff == nil || result.Proposal == nil || result.Proposal.ID != action.ProposalID {
		return receipt, artifactError("review_diff_missing", "The change for this file could not be loaded.")
	}
	// Viewing shows the proposal as it is now; approving it checks currency at apply time.
	if result.Proposal.Revision != action.Revision || result.Proposal.Digest != action.Digest {
		s.log.InfoContext(ctx, "run artifact diff moved", "receipt", true, "run_id", receipt.RunID, "command_id", receipt.CommandID, "proposal_id", action.ProposalID,
			"requested_revision", action.Revision, "revision", result.Proposal.Revision, "requested_digest", action.Digest, "digest", result.Proposal.Digest, "decision", "snapshot_moved")
	}
	receipt.Effect, receipt.State, receipt.ProposalID, receipt.Revision, receipt.Digest, receipt.Path, receipt.LocationID, receipt.Diff = "review_diff_loaded", "loaded", action.ProposalID, result.Proposal.Revision, result.Proposal.Digest, action.Path, action.LocationID, result.Diff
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

func interruptedReceipt(receipt seam.RunArtifactsOpenReceipt) seam.RunArtifactsOpenReceipt {
	receipt.State, receipt.Effect, receipt.ErrorCode = "interrupted", "external_effect_unconfirmed", "action_outcome_interrupted"
	return receipt
}

func (s *Store) sourceObject(ctx context.Context, principal, runID, snapshotID seam.OpaqueID, action *seam.RunArtifactAction) (objects.Ref, error) {
	// Independent evidence must remain usable when publication records are unreadable.
	if e, ok := s.mem.exportBySource(principal, runID, action.SourceID); ok {

		return objects.Ref{Digest: e.Digest, MediaType: e.Media, Size: e.Size}, nil
	}
	v, ok, versionErr := s.publishedVersion(ctx, runID, action.VersionID)
	if ok {
		return objects.Ref{Digest: v.Digest, MediaType: v.Media, Size: v.Size}, nil
	}
	if action.ProposalID != "" {
		if ref, reviewErr := s.reviewVersionObject(ctx, snapshotID, action); reviewErr == nil {
			return ref, nil
		} else if !errors.Is(reviewErr, errUnretained) {
			return objects.Ref{}, reviewErr
		}
	}
	rows, err := s.sources.LogExports(ctx, string(principal), runID)
	for _, row := range rows {
		if row.ReceiptID == string(action.SourceID) {
			return objects.Ref{Digest: row.Digest, MediaType: row.MediaType, Size: row.Size}, nil
		}
	}
	if err != nil {
		return objects.Ref{}, err
	}
	if versionErr != nil {
		return objects.Ref{}, versionErr
	}
	return objects.Ref{}, artifactError("evidence_source_missing", "The exact retained evidence version is no longer available.")
}
