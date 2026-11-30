package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CaptureRunTranscripts exports only the parent and qualified accepted
// invocations attached to the retained run. It runs from the independent
// evidence refresh loop. A run that has not ended only REFERENCES each live
// conversation (transcript_refs.go); the immutable copy is taken once, when
// the run has ended or the operator opens the transcript.
// While a capture runs, readers see the status the last capture settled and
// every export already recorded; the status changes when this capture settles.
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
		if err := s.captureTranscript(ctx, info, target); err != nil {
			failures = append(failures, err)
			if isContextFailure(err) {
				break
			}
			attrs := append([]any{"run_id", run, "conversation_id", target.ConversationID, "attempt_id", target.AttemptID}, errorAttrs(err)...)
			switch {
			case transcriptTooLarge(err):
				// A finished run's transcript over objects.MaxSize cannot be copied, now or at any later start: the run
				// is recorded with this named issue and not exported again (RefreshRunEvidence). Before, it was retried
				// at every start, decoding the whole transcript each time (Friday 2026-11-27's Main chat is 232.7 MB),
				// and warned each time with no cause. The conversation itself is still where it was.
				issues = append(issues, seam.RunArtifactIssue{Source: "transcripts", Identity: target.ConversationID, Code: "transcript_too_large"})
				s.settleTooLarge(key, "run transcript evidence not copied: the transcript is over the object size bound", append(attrs, "max_bytes", objects.MaxSize)...)
			case missingConversation(err):
				// Settled once per episode by RefreshRunEvidence (settleOnGone): no later refresh can change it.
				issues = append(issues, seam.RunArtifactIssue{Source: "transcripts", Identity: target.ConversationID, Code: "source_read_failed"})
			default:
				issues = append(issues, seam.RunArtifactIssue{Source: "transcripts", Identity: target.ConversationID, Code: "source_read_failed"})
				s.warnOnTransition(key, "run transcript evidence unavailable", attrs...)
			}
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

func (s *Store) captureTranscript(ctx context.Context, info RunInfo, target seam.RunTranscriptTarget) error {
	if !info.Finished() {
		return s.referenceTranscript(ctx, info, target)
	}
	body, transcript, err := s.encodeTranscript(ctx, target)
	if err != nil {
		return err
	}
	// Copied only when the bytes differ from the copy the run already has: the object store is not written and
	// re-verified for a transcript that did not change.
	if sum := digest(body); s.mem.hasTranscriptDigest(seam.OpaqueID(info.Principal), target.RunID, target.ConversationID, target.AttemptID, sum) {
		if s.mem.dropReference(target.RunID, target.ConversationID, target.AttemptID) {
			s.evidenceChanged(target.RunID)
		}
		s.noteTranscript(tallyUnchanged, 0)
		s.log.DebugContext(ctx, "run transcript evidence decision", "run_id", target.RunID, "conversation_id", target.ConversationID, "decision", "unchanged",
			"reason", "same_digest", "digest", sum, "run_state", info.State)
		return nil
	}
	ref, err := s.objects.Put(ctx, body, "application/json")
	if err != nil {
		return err
	}
	return s.storeTranscriptExport(ctx, info, target, ref, transcript)
}

func (s *Store) loadTargetTranscript(ctx context.Context, target seam.RunTranscriptTarget) (seam.Transcript, error) {
	load := s.transcripts.LoadTranscript
	// An archived conversation still exists; its retained transcript is exported like a live one.
	if historical, ok := s.transcripts.(interface {
		LoadHistoricalTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error)
	}); ok {
		load = historical.LoadHistoricalTranscript
	}
	transcript, loadErr := load(ctx, target.ConversationID)
	if loadErr != nil {
		return seam.Transcript{}, loadErr
	}
	if transcript.Conversation.ConversationID != target.ConversationID || transcript.Conversation.StandingAgentID != target.StandingAgentID {
		return seam.Transcript{}, artifactError("transcript_identity_mismatch", "The transcript reader returned a different retained conversation identity.")
	}
	return transcript, nil
}

// putTranscript reads the conversation as it is now and stores it in the object store.
func (s *Store) putTranscript(ctx context.Context, target seam.RunTranscriptTarget) (objects.Ref, seam.Transcript, error) {
	body, transcript, err := s.encodeTranscript(ctx, target)
	if err != nil {
		return objects.Ref{}, seam.Transcript{}, err
	}
	ref, putErr := s.objects.Put(ctx, body, "application/json")
	return ref, transcript, putErr
}

// encodeTranscript reads the conversation as it is now and encodes the copy of it the object store keeps.
func (s *Store) encodeTranscript(ctx context.Context, target seam.RunTranscriptTarget) ([]byte, seam.Transcript, error) {
	transcript, err := s.loadTargetTranscript(ctx, target)
	if err != nil {
		return nil, seam.Transcript{}, err
	}
	body, marshalErr := json.Marshal(struct {
		Schema     string                   `json:"schema"`
		Target     seam.RunTranscriptTarget `json:"target"`
		Head       seam.OpaqueID            `json:"head_id"`
		Generation int                      `json:"generation"`
		Transcript seam.Transcript          `json:"transcript"`
	}{transcriptSchema, target, transcript.Conversation.HeadID, transcript.Conversation.Generation, transcript})
	if marshalErr != nil {
		return nil, seam.Transcript{}, marshalErr
	}
	return body, transcript, nil
}

// storeTranscriptExport records the one copy of a finished run's transcript (captureTranscript has already found its
// digest new to the run). A reference taken while
// the run was live is upgraded in place, keeping its source id, so a snapshot of the catalog that
// names it still opens. The object store holds the bytes; the readable view under
// run-artifacts/retained is made when the operator opens the file (materializeObject), not here.
func (s *Store) storeTranscriptExport(ctx context.Context, info RunInfo, target seam.RunTranscriptTarget, ref objects.Ref, transcript seam.Transcript) error {
	principal := seam.OpaqueID(info.Principal)
	name := transcriptName(target.ConversationID, transcript.Conversation.Generation, transcript.Conversation.HeadID)
	if err := s.transcriptTargets.ValidateRunTranscriptTarget(ctx, target); err != nil {
		return err
	}
	_, path, err := retainedViewPath(filepath.Dir(s.objects.Root), ref.Digest, name)
	if err != nil {
		return err
	}
	coverage := map[string]any{"conversation_id": target.ConversationID, "head_id": transcript.Conversation.HeadID, "generation": transcript.Conversation.Generation,
		"entry_count": len(transcript.Entries), "continuation_present": transcript.Continuation != nil, "operation_id": target.OperationID, "sequence": target.Sequence}
	upgraded := s.mem.settleTranscript(&exportRecord{ID: seam.NewOpaqueID(), Artifact: seam.NewOpaqueID(), Source: seam.NewOpaqueID(), Principal: principal, Run: target.RunID,
		Kind: "transcript", Resource: target.ConversationID, Attempt: target.AttemptID, Path: path, Digest: ref.Digest, Media: ref.MediaType,
		Size: ref.Size, Coverage: mustJSON(coverage), Created: time.Now().UTC(), Target: target})
	s.evidenceChanged(target.RunID)
	s.noteTranscript(tallyCopied, ref.Size)
	s.log.InfoContext(ctx, "run transcript evidence exported", "run_id", target.RunID, "conversation_id", target.ConversationID, "digest", ref.Digest, "bytes", ref.Size,
		"decision", "copied", "reason", "run_ended", "run_state", info.State, "upgraded_reference", upgraded)
	return nil
}
