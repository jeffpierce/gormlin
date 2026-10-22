package runartifacts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) OpenRunArtifact(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunArtifactsOpenCommand) (seam.RunArtifactsOpenReceipt, error) {
	if s == nil || s.ledger == nil || command.CommandID == "" || command.RunID == "" || command.SnapshotID == "" || command.ArtifactID == "" || command.SourceID == "" || (command.Action != "open" && command.Action != "diff") {
		return seam.RunArtifactsOpenReceipt{}, artifactError("open_shape", "The run artifact action is incomplete or unsupported.")
	}
	config := EditorConfig{}
	if command.Action == "open" && s.editor != nil {
		config = s.editor()
	}
	digest, err := openRequestDigest(endpoint, command)
	if err != nil {
		return seam.RunArtifactsOpenReceipt{}, err
	}
	prepared, ref, action, err := s.prepareOpen(ctx, endpoint, command, digest, config)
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
	if saveErr := s.saveOpenReceipt(ctx, endpoint.PrincipalID, digest, prepared); saveErr != nil {
		// The durable launching row is retained. A later replay reports uncertainty
		// instead of launching a second editor or repeating an external effect.
		return uncertainReceipt(prepared), nil
	}
	return prepared, nil
}

func (s *Store) prepareOpen(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunArtifactsOpenCommand, digest string, config EditorConfig) (seam.RunArtifactsOpenReceipt, objects.Ref, *seam.RunArtifactAction, error) {
	receipt := seam.RunArtifactsOpenReceipt{CommandID: command.CommandID, RunID: command.RunID, ArtifactID: command.ArtifactID, SourceID: command.SourceID, LocationID: command.LocationID}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return receipt, objects.Ref{}, nil, err
	}
	defer tx.Rollback()
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
			return receipt, objects.Ref{}, nil, err
		}
	}
	var priorDigest, state, raw string
	err = tx.QueryRow(ctx, `SELECT request_digest,state,receipt_json FROM run_artifact_open_commands WHERE principal_id=? AND command_id=?`, string(endpoint.PrincipalID), string(command.CommandID)).Scan(&priorDigest, &state, &raw)
	if err == nil {
		if priorDigest != digest {
			return receipt, objects.Ref{}, nil, artifactError("open_command_reused", "This command ID is already bound to a different artifact action.")
		}
		if jsonUnmarshalBounded(raw, &receipt) != nil {
			return receipt, objects.Ref{}, nil, artifactError("open_receipt_corrupt", "The retained artifact action receipt is invalid.")
		}
		if state == "launching" {
			return uncertainReceipt(receipt), objects.Ref{}, nil, nil
		}
		receipt.Replayed = true
		return receipt, objects.Ref{}, nil, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return receipt, objects.Ref{}, nil, err
	}
	var owner string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM run_artifact_catalog_snapshots WHERE snapshot_id=? AND run_id=?`, string(command.SnapshotID), string(command.RunID)).Scan(&owner); err != nil {
		return receipt, objects.Ref{}, nil, err
	}
	if owner != string(endpoint.PrincipalID) {
		return receipt, objects.Ref{}, nil, artifactError("open_principal", "The selected artifact snapshot belongs to another principal.")
	}
	var encoded string
	if err = tx.QueryRow(ctx, `SELECT entry_json FROM run_artifact_catalog_files WHERE snapshot_id=? AND artifact_id=?`, string(command.SnapshotID), string(command.ArtifactID)).Scan(&encoded); err != nil {
		return receipt, objects.Ref{}, nil, err
	}
	var file seam.RunArtifactFile
	if jsonUnmarshalBounded(encoded, &file) != nil || file.Action == nil || file.Action.SourceID != command.SourceID || file.Action.Kind != command.Action || (file.Action.VersionID != "" && file.Action.VersionID != command.VersionID) || (file.Action.LocationID != "" && file.Action.LocationID != command.LocationID) {
		return receipt, objects.Ref{}, nil, artifactError("open_stale_action", "The selected artifact action no longer matches this exact snapshot source.")
	}
	action := file.Action
	if action.Path == "" {
		action.Path = file.Path
	}
	var ref objects.Ref
	if command.Action == "open" {
		ref, err = s.sourceObject(ctx, tx, command.RunID, command.SnapshotID, action)
		if err != nil {
			return receipt, ref, nil, err
		}
	}
	receipt.State = "launching"
	encodedReceipt, _ := json.Marshal(receipt)
	configRaw, _ := json.Marshal(config)
	_, err = tx.Exec(ctx, `INSERT INTO run_artifact_open_commands(principal_id,command_id,request_digest,run_id,snapshot_id,artifact_id,source_id,editor_config_revision,editor_config_json,state,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(endpoint.PrincipalID), string(command.CommandID), digest, string(command.RunID), string(command.SnapshotID), string(command.ArtifactID), string(command.SourceID), config.Revision, string(configRaw), "launching", string(encodedReceipt), nowText(), nowText())
	if err != nil {
		return receipt, ref, nil, err
	}
	if err = tx.Commit(); err != nil {
		return receipt, ref, nil, err
	}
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

func (s *Store) saveOpenReceipt(ctx context.Context, principal seam.OpaqueID, digest string, receipt seam.RunArtifactsOpenReceipt) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, _ := json.Marshal(receipt)
	_, err = tx.Exec(ctx, `UPDATE run_artifact_open_commands SET state=?,receipt_json=?,updated_at=? WHERE principal_id=? AND command_id=? AND request_digest=? AND state='launching'`, receipt.State, string(raw), nowText(), string(principal), string(receipt.CommandID), digest)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func openRequestDigest(endpoint seam.SurfaceEndpoint, command seam.RunArtifactsOpenCommand) (string, error) {
	raw, err := json.Marshal(struct {
		Principal seam.OpaqueID                `json:"principal"`
		Command   seam.RunArtifactsOpenCommand `json:"command"`
	}{endpoint.PrincipalID, command})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func uncertainReceipt(receipt seam.RunArtifactsOpenReceipt) seam.RunArtifactsOpenReceipt {
	receipt.State, receipt.Effect, receipt.ErrorCode = "uncertain", "external_effect_unconfirmed", "action_outcome_uncertain"
	return receipt
}

func nowText() string { return time.Now().UTC().Format(time.RFC3339Nano) }

type artifactQueryer interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func (s *Store) sourceObject(ctx context.Context, tx artifactQueryer, runID, snapshotID seam.OpaqueID, action *seam.RunArtifactAction) (objects.Ref, error) {
	var digest, media string
	var size int64
	err := tx.QueryRow(ctx, `SELECT v.object_digest,v.object_media_type,v.object_size FROM run_artifact_file_versions v JOIN run_artifact_publications p ON p.publication_id=v.publication_id WHERE p.run_id=? AND v.version_id=? AND p.principal_id=(SELECT principal_id FROM run_artifact_catalog_snapshots WHERE snapshot_id=?)`, string(runID), string(action.VersionID), string(snapshotID)).Scan(&digest, &media, &size)
	if err == nil {
		return objects.Ref{Digest: digest, MediaType: media, Size: size}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return objects.Ref{}, err
	}
	if action.ProposalID != "" {
		if ref, reviewErr := s.reviewVersionObject(ctx, tx, snapshotID, action); reviewErr == nil {
			return ref, nil
		} else if !errors.Is(reviewErr, sql.ErrNoRows) {
			return objects.Ref{}, reviewErr
		}
	}
	// SourceID is the exact immutable export version. ArtifactID is the stable
	// logical file identity and can intentionally span multiple transcript versions.
	err = tx.QueryRow(ctx, `SELECT e.object_digest,e.object_media_type,e.object_size FROM run_artifact_evidence_exports e WHERE e.run_id=? AND e.source_id=? AND e.principal_id=(SELECT principal_id FROM run_artifact_catalog_snapshots WHERE snapshot_id=?)`, string(runID), string(action.SourceID), string(snapshotID)).Scan(&digest, &media, &size)
	if err == nil {
		return objects.Ref{Digest: digest, MediaType: media, Size: size}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return objects.Ref{}, err
	}
	err = tx.QueryRow(ctx, `SELECT l.digest,l.media_type,l.size FROM dag_log_exports l WHERE l.principal_id=(SELECT principal_id FROM run_artifact_catalog_snapshots WHERE snapshot_id=?) AND l.run_id=? AND l.receipt_id=?`, string(snapshotID), string(runID), string(action.SourceID)).Scan(&digest, &media, &size)
	if err == nil {
		return objects.Ref{Digest: digest, MediaType: media, Size: size}, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return objects.Ref{}, artifactError("evidence_source_missing", "The exact retained evidence version is no longer available.")
	}
	return objects.Ref{}, err
}
