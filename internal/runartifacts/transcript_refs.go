package runartifacts

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const transcriptSchema = "gormlin.run_artifacts.transcript.v1"

// transcriptName is the readable name of a transcript copy. The prune pass (prune.go) recognises
// copies by it.
func transcriptName(conversation seam.OpaqueID, generation int, head seam.OpaqueID) string {
	return "transcript-" + shortIdentity(conversation) + "-g" + strconv.Itoa(generation) + "-" + shortIdentity(head) + ".json"
}

// referenceTranscript freezes the terminal coordinate without freezing the
// bytes: Open resolves the original file wherever the owner now keeps it.
func (s *Store) referenceTranscript(ctx context.Context, info RunInfo, target seam.RunTranscriptTarget) error {
	c := seam.ConversationCoordinate{ConversationID: target.ConversationID, StandingAgentID: target.StandingAgentID, HeadID: target.HeadID, Generation: target.Generation}
	c, size, err := s.transcripts.ArtifactTranscript(ctx, c)
	deleted := transcriptDeleted(err)
	if err != nil && !deleted {
		return err
	}
	target.HeadID, target.Generation = c.HeadID, c.Generation
	rec := exportRecord{ID: seam.NewOpaqueID(), Artifact: seam.NewOpaqueID(), Source: seam.NewOpaqueID(),
		Principal: seam.OpaqueID(info.Principal), Run: target.RunID, Kind: "transcript", Resource: target.ConversationID, Attempt: target.AttemptID,
		Path: strings.TrimSuffix(transcriptName(c.ConversationID, c.Generation, c.HeadID), ".json") + ".jsonl", Media: "application/x-ndjson",
		Size: size, Created: time.Now().UTC(), Referenced: true, Settled: info.Finished(), Deleted: deleted, Head: string(c.HeadID), Generation: c.Generation, Target: target}
	saved, changed := s.mem.putReference(rec)
	if changed {
		s.evidenceChanged(rec.Run)
	}
	decision, reason := "referenced", "conversation_file"
	if saved.Deleted {
		reason = "conversation_deleted"
	}
	if !saved.Referenced {
		decision, reason = "copied", "existing_legacy_copy"
	}
	s.log.DebugContext(ctx, "run transcript evidence decision", "run_id", rec.Run, "conversation_id", rec.Resource,
		"decision", decision, "reason", reason, "bytes", saved.Size, "head_id", saved.Head, "generation", saved.Generation)
	return nil
}

func transcriptDeleted(err error) bool {
	return errors.Is(err, os.ErrNotExist) || missingConversation(err)
}

func (rec exportRecord) coordinate() seam.ConversationCoordinate {
	return seam.ConversationCoordinate{ConversationID: rec.Resource, StandingAgentID: rec.Target.StandingAgentID, HeadID: seam.OpaqueID(rec.Head), Generation: rec.Generation}
}

func (m *memory) putReference(rec exportRecord) (exportRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, old := range m.exports {
		if old.Run != rec.Run || old.Kind != rec.Kind || old.Resource != rec.Resource || old.Attempt != rec.Attempt {
			continue
		}
		// A legacy copy remains the evidence for the same coordinate. A
		// terminal reference keeps the first head even if the run is revised.
		if !old.Referenced || old.Settled || (old.Target == rec.Target && old.Size == rec.Size && old.Deleted == rec.Deleted && old.Settled == rec.Settled) {
			return *old, false
		}
		rec.ID, rec.Artifact, rec.Source, rec.Created = old.ID, old.Artifact, old.Source, old.Created
		*old = rec
		return rec, true
	}
	m.exports = append(m.exports, &rec)
	return rec, true
}

// heldDigests protects previously copied objects.
func (m *memory) heldDigests() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]bool, len(m.exports))
	for _, r := range m.exports {
		if r.Digest != "" {
			out[r.Digest] = true
		}
	}
	return out
}
