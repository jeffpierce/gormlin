package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CaptureRunArtifactEvidence qualifies a drained command capture using its
// envelope. Its output bytes stay with the job owner.
func (s *Store) CaptureRunArtifactEvidence(ctx context.Context, request seam.RunArtifactEvidenceCapture) (seam.RunArtifactEvidenceReceipt, error) {
	var out seam.RunArtifactEvidenceReceipt
	if s == nil || s.mem == nil || s.jobs == nil || request.RunID == "" || request.ResourceID == "" || request.AttemptID == "" {
		return out, artifactError("evidence_identity", "The exact run output resource is incomplete.")
	}
	s.loadEvidenceRecords()
	if old, ok := s.mem.export("", request.RunID, "job_output", request.ResourceID, request.AttemptID); ok {
		return s.outputReferenceReceipt(ctx, old, "already_recorded"), nil
	}
	target := seam.JobTarget{JobID: request.ResourceID, JobAttemptID: request.AttemptID}
	record, err := s.jobs.Get(ctx, target)
	if missingJob(err) {
		s.log.DebugContext(ctx, "run output evidence decision", "run_id", request.RunID, "resource_id", target.JobID, "attempt_id", target.JobAttemptID,
			"decision", "referenced", "reason", "job_deleted", "bytes", 0)
		return out, nil
	}
	if err != nil {
		return out, err
	}
	origin := record.Producer
	if origin.PrincipalID == "" || origin.Upstream == nil || origin.Upstream.RunID != request.RunID || record.State != seam.JobTerminal || record.JobID != target.JobID || record.JobAttemptID != target.JobAttemptID {
		return out, artifactError("evidence_scope", "The command output is not a terminal resource owned by this run.")
	}
	if record.Output == nil {
		return out, artifactError("evidence_incomplete", "The command has no output capture.")
	}
	coverage := *record.Output
	if coverage.JobTarget != target || !coverage.Closed || !coverage.DrainComplete || coverage.UnobservedTail {
		return out, artifactError("evidence_incomplete", "Command output is not fully closed and drained; its actual retained coverage remains available as a resource.")
	}
	if record.Exit == nil || !record.Exit.RootExited || !record.Exit.GroupEmpty || !record.Exit.OutputDrainComplete || record.Exit.RootExitCode == nil {
		return out, artifactError("evidence_exit_unobserved", "The job has no observed terminal exit; output remains retained but is not exported as a completed run file.")
	}
	rec, changed := s.mem.putReference(exportRecord{ID: seam.NewOpaqueID(), Artifact: seam.NewOpaqueID(), Source: seam.NewOpaqueID(),
		Principal: origin.PrincipalID, Run: request.RunID, Kind: "job_output", Resource: target.JobID, Attempt: target.JobAttemptID,
		Path: "job-output-" + shortIdentity(target.JobID) + "-" + shortIdentity(target.JobAttemptID), Size: coverage.RetainedBytes, Coverage: mustJSON(coverage),
		ExitObserved: true, ExitCode: exitCode(record.Exit), Referenced: true, Settled: true, Created: time.Now().UTC()})
	if changed {
		s.evidenceChanged(request.RunID)
	}
	return s.outputReferenceReceipt(ctx, rec, "retained_job_output"), nil
}

func (s *Store) outputReferenceReceipt(ctx context.Context, rec exportRecord, reason string) seam.RunArtifactEvidenceReceipt {
	decision := "referenced"
	if !rec.Referenced {
		decision, reason = "copied", "existing_legacy_copy"
	}
	s.log.DebugContext(ctx, "run output evidence decision", "run_id", rec.Run, "resource_id", rec.Resource,
		"attempt_id", rec.Attempt, "decision", decision, "reason", reason, "bytes", rec.Size)
	return seam.RunArtifactEvidenceReceipt{RunID: rec.Run, PublicationID: rec.ID, ArtifactID: rec.Artifact, SourceID: rec.Source,
		Path: rec.Path, Digest: rec.Digest, Size: rec.Size, ExitObserved: rec.ExitObserved, ExitCode: rec.ExitCode}
}

func missingJob(err error) bool {
	var typed interface{ JobErrorCode() seam.Code }
	return errors.As(err, &typed) && typed.JobErrorCode() == seam.CodeJobMissing
}

func exitCode(exit *seam.JobProcessExit) *int {
	if exit == nil || exit.RootExitCode == nil {
		return nil
	}
	value := int(*exit.RootExitCode)
	return &value
}
func mustJSON(value any) string { raw, _ := json.Marshal(value); return strings.TrimSpace(string(raw)) }
