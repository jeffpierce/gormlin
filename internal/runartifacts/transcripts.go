package runartifacts

import (
	"context"

	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CaptureRunTranscripts records qualified conversation coordinates without loading transcript bodies.
func (s *Store) CaptureRunTranscripts(ctx context.Context, run seam.OpaqueID) error {
	if s == nil || s.mem == nil || s.transcripts == nil || s.transcriptTargets == nil || run == "" {
		return artifactError("transcript_reader_unavailable", "The qualified transcript reader is unavailable.")
	}
	s.transcriptCapture.Lock()
	defer s.transcriptCapture.Unlock()
	info, err := s.sources.ReadRun(ctx, run)
	if err != nil {
		if isContextFailure(err) {
			return err
		}
		s.setTranscriptIssues(run, []seam.RunArtifactIssue{{Source: "transcripts", Code: "source_read_failed"}})
		return err
	}
	targets, err := s.transcriptTargets.ResolveRunTranscriptTargets(ctx, run)
	if err != nil {
		if isContextFailure(err) {
			return err
		}
		s.setTranscriptIssues(run, []seam.RunArtifactIssue{{Source: "transcripts", Code: "source_read_failed"}})
		return err
	}
	issues := []seam.RunArtifactIssue{}
	var failures []error
	seen := map[seam.OpaqueID]bool{}
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if target.RunID != run || target.ConversationID == "" || seen[target.ConversationID] {
			continue
		}
		seen[target.ConversationID] = true
		key := "transcript_target:" + string(run) + ":" + string(target.ConversationID)
		if err := s.referenceTranscript(ctx, info, target); err != nil {
			failures = append(failures, err)
			if isContextFailure(err) {
				break
			}
			attrs := append([]any{"run_id", run, "conversation_id", target.ConversationID, "attempt_id", target.AttemptID}, errorAttrs(err)...)
			issues = append(issues, seam.RunArtifactIssue{Source: "transcripts", Identity: target.ConversationID, Code: "source_read_failed"})
			s.warnOnTransition(key, "run transcript evidence unavailable", attrs...)
		} else {
			s.noted.Recover(s.log, key, "run transcript evidence recovered", "run_id", run, "conversation_id", target.ConversationID)
		}
	}
	joined := errors.Join(failures...)
	if isContextFailure(joined) {
		// This list is a complete Board snapshot, not progress. Keep the previous full list until a later
		// capture reaches every target; the prefix exported above remains available independently.
		return joined
	}
	s.setTranscriptIssues(run, issues)
	return joined
}
