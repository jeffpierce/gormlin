package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type outputExport struct {
	Schema   string                 `json:"schema"`
	Target   seam.JobTarget         `json:"target"`
	Coverage seam.JobOutputCoverage `json:"coverage"`
	Parts    []seam.JobOutputPart   `json:"parts"`
}

// CaptureRunArtifactEvidence exports one exact, fully drained command capture.
// Object-store paths are immutable physical files; incomplete captures remain
// resources and are never promoted to file rows.
func (s *Store) CaptureRunArtifactEvidence(ctx context.Context, request seam.RunArtifactEvidenceCapture) (seam.RunArtifactEvidenceReceipt, error) {
	var out seam.RunArtifactEvidenceReceipt
	if s == nil || s.ledger == nil || request.RunID == "" || request.ResourceID == "" || request.AttemptID == "" {
		return out, artifactError("evidence_identity", "The exact run output resource is incomplete.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	var principal, producerRaw, recordRaw string
	err = tx.QueryRow(ctx, `SELECT principal_id,producer_json,record_json FROM command_jobs WHERE job_id=? AND job_attempt_id=?`, string(request.ResourceID), string(request.AttemptID)).Scan(&principal, &producerRaw, &recordRaw)
	if err != nil {
		return out, err
	}
	var origin seam.JobProducer
	var record seam.JobRecord
	if json.Unmarshal([]byte(producerRaw), &origin) != nil || json.Unmarshal([]byte(recordRaw), &record) != nil || principal == "" || origin.PrincipalID != seam.OpaqueID(principal) || origin.Upstream == nil || origin.Upstream.RunID != request.RunID || record.State != seam.JobTerminal {
		return out, artifactError("evidence_scope", "The command output is not a terminal resource owned by this run.")
	}
	var durable, retained, dropped int64
	var closed, drained, unknown int
	var reasons string
	err = tx.QueryRow(ctx, `SELECT durable_through,retained_bytes,dropped_bytes,closed,drain_complete,unknown_tail,loss_reasons_json FROM command_job_output_captures WHERE job_id=? AND job_attempt_id=?`, string(request.ResourceID), string(request.AttemptID)).Scan(&durable, &retained, &dropped, &closed, &drained, &unknown, &reasons)
	if err != nil {
		return out, err
	}
	coverage := seam.JobOutputCoverage{JobTarget: seam.JobTarget{JobID: request.ResourceID, JobAttemptID: request.AttemptID}, DurableThrough: durable, RetainedBytes: retained, DroppedBytes: dropped, Closed: closed != 0, DrainComplete: drained != 0, UnknownTail: unknown != 0, LossReasons: []string{}}
	_ = json.Unmarshal([]byte(reasons), &coverage.LossReasons)
	if !coverage.Closed || !coverage.DrainComplete || coverage.UnknownTail {
		return out, artifactError("evidence_incomplete", "Command output is not fully closed and drained; its actual retained coverage remains available as a resource.")
	}
	var oldID, oldArtifact, oldSource, oldPath, oldDigest string
	var oldSize int64
	err = tx.QueryRow(ctx, `SELECT export_id,artifact_id,source_id,path,object_digest,object_size FROM run_artifact_evidence_exports WHERE principal_id=? AND run_id=? AND resource_kind='job_output' AND resource_id=? AND attempt_id=?`, principal, string(request.RunID), string(request.ResourceID), string(request.AttemptID)).Scan(&oldID, &oldArtifact, &oldSource, &oldPath, &oldDigest, &oldSize)
	if err == nil {
		return seam.RunArtifactEvidenceReceipt{RunID: request.RunID, PublicationID: seam.OpaqueID(oldID), ArtifactID: seam.OpaqueID(oldArtifact), SourceID: seam.OpaqueID(oldSource), Path: oldPath, Digest: oldDigest, Size: oldSize, ExitObserved: record.Exit != nil, ExitCode: exitCode(record.Exit)}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	parts := make([]seam.JobOutputPart, 0)
	rows, err := tx.Query(ctx, `SELECT start_offset,end_offset,source,object_digest,object_media_type,object_size FROM command_job_output_segments WHERE job_id=? AND job_attempt_id=? ORDER BY start_offset`, string(request.ResourceID), string(request.AttemptID))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p seam.JobOutputPart
		var source, digest, media string
		var size int64
		if err = rows.Scan(&p.Start, &p.End, &source, &digest, &media, &size); err != nil {
			rows.Close()
			return out, err
		}
		data, readErr := s.objects.Read(ctx, objects.Ref{Digest: digest, MediaType: media, Size: size})
		if readErr != nil {
			rows.Close()
			return out, readErr
		}
		p.Source = seam.JobOutputSource(source)
		p.Data = data
		parts = append(parts, p)
		if len(parts) > 8192 {
			rows.Close()
			return out, artifactError("evidence_bound", "Retained command output exceeds the export part bound.")
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	if record.Exit == nil || !record.Exit.RootExited || !record.Exit.GroupEmpty || !record.Exit.OutputDrainComplete || record.Exit.RootExitCode == nil {
		return out, artifactError("evidence_exit_unknown", "The job has no observed terminal exit; output remains retained but is not exported as a completed run file.")
	}
	body, err := json.Marshal(outputExport{Schema: "gormlin.run_artifacts.job-output.v1", Target: coverage.JobTarget, Coverage: coverage, Parts: parts})
	if err != nil {
		return out, err
	}
	ref, err := s.objects.Put(ctx, body, "application/json")
	if err != nil {
		return out, err
	}
	publication, artifactID, sourceID := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	name := "job-output-" + shortIdentity(request.ResourceID) + "-" + shortIdentity(request.AttemptID) + ".json"
	path, err := s.materializeObject(ctx, ref, name)
	if err != nil {
		return out, err
	}
	if err = tx.Close(); err != nil {
		return out, err
	}
	w, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer w.Rollback()
	if err = s.requalifyEvidenceTx(ctx, w, request, principal); err != nil {
		return out, err
	}
	_, err = w.Exec(ctx, `INSERT INTO run_artifact_evidence_exports(export_id,principal_id,run_id,resource_kind,resource_id,attempt_id,artifact_id,source_id,path,object_digest,object_media_type,object_size,coverage_json,exit_observed,exit_code,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`, string(publication), principal, string(request.RunID), "job_output", string(request.ResourceID), string(request.AttemptID), string(artifactID), string(sourceID), path, ref.Digest, ref.MediaType, ref.Size, mustJSON(coverage), nullableExit(record.Exit), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil { // Another refresh may have exported the same immutable capture.
		_ = w.Rollback()
		if existing, readErr := s.readEvidenceReceipt(ctx, request, principal); readErr == nil {
			return existing, nil
		}
		return out, err
	}
	if err = w.Commit(); err != nil {
		return out, err
	}
	s.log.InfoContext(ctx, "run output evidence exported", "receipt", true, "run_id", request.RunID, "resource_id", request.ResourceID, "attempt_id", request.AttemptID, "digest", ref.Digest, "bytes", ref.Size)
	return seam.RunArtifactEvidenceReceipt{RunID: request.RunID, PublicationID: publication, ArtifactID: artifactID, SourceID: sourceID, Path: path, Digest: ref.Digest, Size: ref.Size, ExitObserved: true, ExitCode: exitCode(record.Exit)}, nil
}

func (s *Store) readEvidenceReceipt(ctx context.Context, request seam.RunArtifactEvidenceCapture, principal string) (seam.RunArtifactEvidenceReceipt, error) {
	var out seam.RunArtifactEvidenceReceipt
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	var id, artifact, source, path, digestValue string
	var size int64
	var exit int
	var code sql.NullInt64
	err = tx.QueryRow(ctx, `SELECT export_id,artifact_id,source_id,path,object_digest,object_size,exit_observed,exit_code FROM run_artifact_evidence_exports WHERE principal_id=? AND run_id=? AND resource_kind='job_output' AND resource_id=? AND attempt_id=?`, principal, string(request.RunID), string(request.ResourceID), string(request.AttemptID)).Scan(&id, &artifact, &source, &path, &digestValue, &size, &exit, &code)
	if err != nil {
		return out, err
	}
	out = seam.RunArtifactEvidenceReceipt{RunID: request.RunID, PublicationID: seam.OpaqueID(id), ArtifactID: seam.OpaqueID(artifact), SourceID: seam.OpaqueID(source), Path: path, Digest: digestValue, Size: size, ExitObserved: exit != 0}
	if code.Valid {
		value := int(code.Int64)
		out.ExitCode = &value
	}
	return out, nil
}

func (s *Store) requalifyEvidenceTx(ctx context.Context, tx *ledger.WriteTx, request seam.RunArtifactEvidenceCapture, principal string) error {
	var saved, producer string
	if err := tx.QueryRow(ctx, `SELECT principal_id,producer_json FROM command_jobs WHERE job_id=? AND job_attempt_id=?`, string(request.ResourceID), string(request.AttemptID)).Scan(&saved, &producer); err != nil {
		return err
	}
	var origin seam.JobProducer
	if json.Unmarshal([]byte(producer), &origin) != nil || saved != principal || origin.Upstream == nil || origin.Upstream.RunID != request.RunID {
		return artifactError("evidence_lineage_changed", "The retained output source no longer matches its run.")
	}
	return nil
}

func exitCode(exit *seam.JobProcessExit) *int {
	if exit == nil {
		return nil
	}
	if exit.RootExitCode == nil {
		return nil
	}
	value := int(*exit.RootExitCode)
	return &value
}
func nullableExit(exit *seam.JobProcessExit) any {
	if exit == nil {
		return nil
	}
	if exit.RootExitCode == nil {
		return nil
	}
	return int(*exit.RootExitCode)
}
func mustJSON(value any) string { raw, _ := json.Marshal(value); return strings.TrimSpace(string(raw)) }

func (s *Store) RefreshRunEvidence(ctx context.Context, runID seam.OpaqueID) error {
	if s == nil || s.ledger == nil || runID == "" {
		return fmt.Errorf("run artifacts: invalid evidence refresh target")
	}
	if err := s.CaptureRunTranscripts(ctx, runID); err != nil {
		s.log.WarnContext(ctx, "run transcript evidence refresh incomplete", "run_id", runID, "cause_type", fmt.Sprintf("%T", err))
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT j.job_id,j.job_attempt_id FROM command_jobs j WHERE json_extract(j.producer_json,'$.upstream.run_id')=? ORDER BY j.created_at,j.job_id`, string(runID))
	if err != nil {
		return err
	}
	type target struct{ job, attempt seam.OpaqueID }
	targets := make([]target, 0)
	for rows.Next() {
		var t target
		if err = rows.Scan(&t.job, &t.attempt); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, t := range targets {
		if _, err = s.CaptureRunArtifactEvidence(ctx, seam.RunArtifactEvidenceCapture{RunID: runID, ResourceID: t.job, AttemptID: t.attempt}); err != nil && !strings.Contains(err.Error(), "not fully closed and drained") {
			s.log.WarnContext(ctx, "run output evidence refresh incomplete", "run_id", runID, "resource_id", t.job, "attempt_id", t.attempt, "cause_type", fmt.Sprintf("%T", err))
		}
	}
	return nil
}
