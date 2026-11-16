package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CaptureRunTranscripts exports only the parent and qualified accepted
// invocations attached to the retained run. It runs from the independent
// evidence refresh loop, so transcript changes become immutable new versions.
// While a capture runs, readers see the status the last capture settled and
// every export already recorded; the status changes when this capture settles.
func (s *Store) CaptureRunTranscripts(ctx context.Context, run seam.OpaqueID) error {
	if s == nil || s.mem == nil || s.transcripts == nil || s.transcriptTargets == nil || run == "" {
		return artifactError("transcript_reader_unavailable", "The qualified transcript reader is unavailable.")
	}
	s.transcriptCapture.Lock()
	defer s.transcriptCapture.Unlock()
	targets, err := s.transcriptTargets.ResolveRunTranscriptTargets(ctx, run)
	if err != nil {
		s.setTranscriptIssues(run, []seam.RunArtifactIssue{{Source: "transcripts", Code: "source_read_failed"}})
		return err
	}
	issues := []seam.RunArtifactIssue{}
	var failures []error
	seen := map[seam.OpaqueID]bool{}
	for _, target := range targets {
		if target.RunID != run || target.ConversationID == "" || seen[target.ConversationID] {
			continue
		}
		seen[target.ConversationID] = true
		key := "transcript_target:" + string(run) + ":" + string(target.ConversationID)
		if err := s.captureTranscript(ctx, target); err != nil {
			issues = append(issues, seam.RunArtifactIssue{Source: "transcripts", Identity: target.ConversationID, Code: "source_read_failed"})
			failures = append(failures, err)
			s.warnOnTransition(key, "run transcript evidence unavailable", append([]any{"run_id", run, "conversation_id", target.ConversationID, "attempt_id", target.AttemptID}, errorAttrs(err)...)...)
		} else {
			s.noted.Recover(s.log, key, "run transcript evidence recovered", "run_id", run, "conversation_id", target.ConversationID)
		}
	}
	s.setTranscriptIssues(run, issues)
	return errors.Join(failures...)
}

func (s *Store) captureTranscript(ctx context.Context, target seam.RunTranscriptTarget) error {
	load := s.transcripts.LoadTranscript
	// An archived conversation still exists; its retained transcript is exported like a live one.
	if historical, ok := s.transcripts.(interface {
		LoadHistoricalTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error)
	}); ok {
		load = historical.LoadHistoricalTranscript
	}
	transcript, loadErr := load(ctx, target.ConversationID)
	if loadErr != nil {
		return loadErr
	}
	if transcript.Conversation.ConversationID != target.ConversationID || transcript.Conversation.StandingAgentID != target.StandingAgentID {
		return artifactError("transcript_identity_mismatch", "The transcript reader returned a different retained conversation identity.")
	}
	body, marshalErr := json.Marshal(struct {
		Schema     string                   `json:"schema"`
		Target     seam.RunTranscriptTarget `json:"target"`
		Head       seam.OpaqueID            `json:"head_id"`
		Generation int                      `json:"generation"`
		Transcript seam.Transcript          `json:"transcript"`
	}{"gormlin.run_artifacts.transcript.v1", target, transcript.Conversation.HeadID, transcript.Conversation.Generation, transcript})
	if marshalErr != nil {
		return marshalErr
	}
	ref, putErr := s.objects.Put(ctx, body, "application/json")
	if putErr != nil {
		return putErr
	}
	return s.storeTranscriptExport(ctx, target, ref, transcript)
}

func (s *Store) storeTranscriptExport(ctx context.Context, target seam.RunTranscriptTarget, ref objects.Ref, transcript seam.Transcript) error {
	run, err := s.sources.ReadRun(ctx, target.RunID)
	if err != nil {
		return err
	}
	principal := seam.OpaqueID(run.Principal)
	if s.mem.hasTranscriptDigest(principal, target.RunID, target.ConversationID, target.AttemptID, ref.Digest) {
		return nil
	}
	name := fmt.Sprintf("transcript-%s-g%d-%s.json", shortIdentity(target.ConversationID), transcript.Conversation.Generation, shortIdentity(transcript.Conversation.HeadID))
	path, err := s.materializeObject(ctx, ref, name)
	if err != nil {
		return err
	}
	if err = s.transcriptTargets.ValidateRunTranscriptTarget(ctx, target); err != nil {
		return err
	}
	coverage := map[string]any{"conversation_id": target.ConversationID, "head_id": transcript.Conversation.HeadID, "generation": transcript.Conversation.Generation,
		"entry_count": len(transcript.Entries), "continuation_present": transcript.Continuation != nil, "operation_id": target.OperationID, "sequence": target.Sequence}
	s.mem.addExport(&exportRecord{ID: seam.NewOpaqueID(), Artifact: seam.NewOpaqueID(), Source: seam.NewOpaqueID(), Principal: principal, Run: target.RunID,
		Kind: "transcript", Resource: target.ConversationID, Attempt: target.AttemptID, Path: path, Digest: ref.Digest, Media: ref.MediaType,
		Size: ref.Size, Coverage: mustJSON(coverage), Created: time.Now().UTC()})
	s.evidenceChanged(target.RunID)
	s.log.InfoContext(ctx, "run transcript evidence exported", "run_id", target.RunID, "conversation_id", target.ConversationID, "digest", ref.Digest, "bytes", ref.Size)
	return nil
}
