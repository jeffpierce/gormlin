package runartifacts

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An original is opened as a bounded view. Its bytes never enter the catalog
// cache, action history, logs, or artifact store.
func (s *Store) openEvidenceReference(ctx context.Context, command seam.RunArtifactsOpenCommand, rec exportRecord, receipt seam.RunArtifactsOpenReceipt) seam.RunArtifactsOpenReceipt {
	var err error
	deleted := false
	switch rec.Kind {
	case "transcript":
		var offset int64
		if command.TranscriptOffset != nil {
			offset = *command.TranscriptOffset
		}
		if offset < 0 || command.OutputCursor != nil || s.transcripts == nil {
			err = artifactError("evidence_cursor", "The transcript preview cursor or reader is unavailable.")
			break
		}
		if _, _, err = s.transcripts.ArtifactTranscript(ctx, rec.coordinate()); err == nil {
			var page []byte
			var more bool
			page, more, err = s.transcripts.ReadArtifactTranscript(ctx, rec.Resource, offset)
			if err == nil {
				receipt.TranscriptPage = &seam.RunArtifactTranscriptPage{Text: strings.ToValidUTF8(string(page), "\uFFFD"), NextOffset: offset + int64(len(page)), HasMore: more}
			}
		}
		deleted = transcriptDeleted(err)
	case "job_output":
		var cursor int64
		if command.OutputCursor != nil {
			cursor = *command.OutputCursor
		}
		if cursor < 0 || command.TranscriptOffset != nil || s.jobs == nil {
			err = artifactError("evidence_cursor", "The command output cursor or reader is unavailable.")
			break
		}
		target := seam.JobTarget{JobID: rec.Resource, JobAttemptID: rec.Attempt}
		var job seam.JobRecord
		job, err = s.jobs.Get(ctx, target)
		if err == nil {
			if job.Producer.PrincipalID != rec.Principal || job.Producer.Upstream == nil || job.Producer.Upstream.RunID != rec.Run || job.Output == nil || job.Output.JobTarget != target {
				err = artifactError("evidence_scope", "The retained output no longer matches this run and attempt.")
			} else {
				var page seam.JobOutputPage
				page, err = s.jobs.Read(ctx, seam.JobOutputQuery{JobTarget: target, Cursor: cursor, MaxBytes: 32 << 10})
				if err == nil {
					receipt.OutputPage = &page
				} else if _, verifyErr := s.jobs.Get(ctx, target); missingJob(verifyErr) {
					err = verifyErr
				} else if errors.Is(err, os.ErrNotExist) {
					err = artifactError("evidence_output_unavailable", "The retained command output file could not be read.")
				}
			}
		}
		deleted = missingJob(err)
	default:
		err = artifactError("evidence_source_missing", "The unknown evidence reference cannot be opened.")
	}
	switch {
	case err == nil:
		receipt.State = seam.RunArtifactOpenLoaded
	case deleted:
		receipt.State = seam.RunArtifactOpenDeleted
		s.mem.markReferenceDeleted(rec.Run, rec.Source)
		s.noteChange(rec.Run)
	default:
		receipt = failedActionReceipt(receipt, err)
	}
	s.log.DebugContext(ctx, "run evidence reference opened", "run_id", rec.Run, "source_id", rec.Source, "kind", rec.Kind,
		"state", receipt.State, "error_code", receipt.ErrorCode)
	return receipt
}
