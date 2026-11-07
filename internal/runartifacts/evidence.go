package runartifacts

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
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
	if s == nil || s.mem == nil || s.jobs == nil || request.RunID == "" || request.ResourceID == "" || request.AttemptID == "" {
		return out, artifactError("evidence_identity", "The exact run output resource is incomplete.")
	}
	record, err := s.jobs.Get(ctx, seam.JobTarget{JobID: request.ResourceID, JobAttemptID: request.AttemptID})
	if err != nil {
		return out, err
	}
	origin, principal := record.Producer, string(record.Producer.PrincipalID)
	if principal == "" || origin.Upstream == nil || origin.Upstream.RunID != request.RunID || record.State != seam.JobTerminal {
		return out, artifactError("evidence_scope", "The command output is not a terminal resource owned by this run.")
	}
	if record.Output == nil {
		return out, artifactError("evidence_incomplete", "The command has no output capture.")
	}
	coverage := *record.Output
	if !coverage.Closed || !coverage.DrainComplete || coverage.UnobservedTail {
		return out, artifactError("evidence_incomplete", "Command output is not fully closed and drained; its actual retained coverage remains available as a resource.")
	}
	if old, exported := s.mem.export(seam.OpaqueID(principal), request.RunID, "job_output", request.ResourceID, request.AttemptID); exported {
		return seam.RunArtifactEvidenceReceipt{RunID: request.RunID, PublicationID: old.ID, ArtifactID: old.Artifact, SourceID: old.Source, Path: old.Path, Digest: old.Digest, Size: old.Size, ExitObserved: record.Exit != nil, ExitCode: exitCode(record.Exit)}, nil
	}
	parts, err := s.readOutputParts(ctx, coverage.JobTarget)
	if err != nil {
		return out, err
	}
	if record.Exit == nil || !record.Exit.RootExited || !record.Exit.GroupEmpty || !record.Exit.OutputDrainComplete || record.Exit.RootExitCode == nil {
		return out, artifactError("evidence_exit_unobserved", "The job has no observed terminal exit; output remains retained but is not exported as a completed run file.")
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
	if err = s.requalifyEvidence(ctx, request, principal); err != nil {
		return out, err
	}
	s.mem.addExport(&exportRecord{ID: publication, Artifact: artifactID, Source: sourceID, Principal: seam.OpaqueID(principal), Run: request.RunID,
		Kind: "job_output", Resource: request.ResourceID, Attempt: request.AttemptID, Path: path, Digest: ref.Digest, Media: ref.MediaType, Size: ref.Size,
		Coverage: mustJSON(coverage), ExitObserved: true, ExitCode: exitCode(record.Exit), Created: time.Now().UTC()})
	s.log.InfoContext(ctx, "run output evidence exported", "run_id", request.RunID, "resource_id", request.ResourceID, "attempt_id", request.AttemptID, "digest", ref.Digest, "bytes", ref.Size)
	return seam.RunArtifactEvidenceReceipt{RunID: request.RunID, PublicationID: publication, ArtifactID: artifactID, SourceID: sourceID, Path: path, Digest: ref.Digest, Size: ref.Size, ExitObserved: true, ExitCode: exitCode(record.Exit)}, nil
}

// requalifyEvidence re-reads the job file so a change of lineage since the
// first read is refused before the export is recorded.
func (s *Store) requalifyEvidence(ctx context.Context, request seam.RunArtifactEvidenceCapture, principal string) error {
	record, err := s.jobs.Get(ctx, seam.JobTarget{JobID: request.ResourceID, JobAttemptID: request.AttemptID})
	if err != nil {
		return err
	}
	origin := record.Producer
	if origin.Upstream == nil || origin.Upstream.RunID != request.RunID {
		return artifactError("evidence_lineage_changed", "The retained output source no longer matches its run.")
	}
	return nil
}

// readOutputParts pages the job's retained output. Gaps are described by the
// exported coverage, not as parts.
func (s *Store) readOutputParts(ctx context.Context, target seam.JobTarget) ([]seam.JobOutputPart, error) {
	parts := make([]seam.JobOutputPart, 0)
	for cursor := int64(0); ; {
		page, err := s.jobs.Read(ctx, seam.JobOutputQuery{JobTarget: target, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, part := range page.Parts {
			if !part.Gap {
				parts = append(parts, part)
			}
		}
		if len(parts) > 8192 {
			return nil, artifactError("evidence_bound", "Retained command output exceeds the export part bound.")
		}
		if !page.HasMore || page.NextCursor <= cursor {
			return parts, nil
		}
		cursor = page.NextCursor
	}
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
func mustJSON(value any) string { raw, _ := json.Marshal(value); return strings.TrimSpace(string(raw)) }

func (s *Store) RefreshRunEvidence(ctx context.Context, runID seam.OpaqueID) error {
	if s == nil || s.mem == nil || s.jobs == nil || runID == "" {
		return fmt.Errorf("run artifacts: invalid evidence refresh target")
	}
	if err := s.CaptureRunTranscripts(ctx, runID); dag.TranscriptTargetMoved(err) {
		s.deferOnMove("transcript:"+string(runID), "run transcript evidence refresh deferred", append([]any{"run_id", runID}, errorAttrs(err)...)...)
	} else if err != nil && missingConversation(err) {
		// The run's conversation is gone from the data root (deleted): nothing can be exported, now or later.
		s.settleOnGone("transcript:"+string(runID), "run transcript evidence not exported: its conversation no longer exists", append([]any{"run_id", runID}, errorAttrs(err)...)...)
	} else if err != nil {
		s.warnOnTransition("transcript:"+string(runID), "run transcript evidence refresh incomplete", append([]any{"run_id", runID}, errorAttrs(err)...)...)
	} else {
		s.noted.Recover(s.log, "transcript:"+string(runID), "run transcript evidence refresh recovered", "run_id", runID, "receipt", true)
	}
	jobs, err := s.jobs.JobsForRun(ctx, runID)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if _, err = s.CaptureRunArtifactEvidence(ctx, seam.RunArtifactEvidenceCapture{RunID: runID, ResourceID: job.JobID, AttemptID: job.JobAttemptID}); err != nil && !isArtifactCause(err, "evidence_incomplete") {
			s.warnOnTransition("output:"+string(runID)+":"+string(job.JobID), "run output evidence refresh incomplete", append([]any{"run_id", runID, "resource_id", job.JobID, "attempt_id", job.JobAttemptID}, errorAttrs(err)...)...)
		}
	}
	return nil
}
