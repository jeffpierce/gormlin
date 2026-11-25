package runartifacts

import (
	"context"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const transcriptSchema = "gormlin.run_artifacts.transcript.v1"

// transcriptName is the readable name of a transcript copy. The prune pass (prune.go) recognises
// copies by it.
func transcriptName(conversation seam.OpaqueID, generation int, head seam.OpaqueID) string {
	return "transcript-" + shortIdentity(conversation) + "-g" + strconv.Itoa(generation) + "-" + shortIdentity(head) + ".json"
}

// referenceTranscript records that a run which has not ended depends on a live conversation. The
// conversation's own transcript file already holds every byte, and it keeps growing while the run
// works, so copying it on every refresh stored the whole transcript again each time (18 GB in a few
// days on Jeff's install, gormlin_bugs:260). One reference per run, conversation and attempt is kept;
// only its head and generation move. The copy is made when the run ends (storeTranscriptExport) or
// when the operator opens the file (snapshotReference).
func (s *Store) referenceTranscript(ctx context.Context, info RunInfo, target seam.RunTranscriptTarget) error {
	if !s.mem.hasReference(target.RunID, target.ConversationID, target.AttemptID) {
		// The first reference proves the conversation can be read and is the one the run names; later
		// refreshes only move its head, which the resolved target already says.
		if _, err := s.loadTargetTranscript(ctx, target); err != nil {
			return err
		}
	}
	name := "transcript-" + shortIdentity(target.ConversationID) + "-live.json"
	coverage := map[string]any{"conversation_id": target.ConversationID, "head_id": target.HeadID, "generation": target.Generation,
		"referenced": true, "operation_id": target.OperationID, "sequence": target.Sequence}
	created, moved := s.mem.upsertReference(&exportRecord{ID: seam.NewOpaqueID(), Artifact: seam.NewOpaqueID(), Source: seam.NewOpaqueID(), Principal: seam.OpaqueID(info.Principal),
		Run: target.RunID, Kind: "transcript", Resource: target.ConversationID, Attempt: target.AttemptID, Path: name, Media: "application/json",
		Coverage: mustJSON(coverage), Created: time.Now().UTC(), Referenced: true, Head: string(target.HeadID), Generation: target.Generation, Target: target})
	outcome := "reference_unchanged"
	switch {
	case created:
		outcome = "reference_created"
		s.evidenceChanged(target.RunID)
	case moved:
		outcome = "reference_moved"
		s.noteChange(target.RunID) // the cached catalog is rebuilt; nothing is pushed for a head that only advanced
	}
	s.noteTranscript(outcome, 0)
	s.log.DebugContext(ctx, "run transcript evidence decision", "run_id", target.RunID, "conversation_id", target.ConversationID, "decision", "referenced",
		"reason", "run_not_ended", "run_state", info.State, "head_id", target.HeadID, "generation", target.Generation, "outcome", outcome)
	return nil
}

// snapshotReference makes the copy a referenced export stands for, because the operator asked to
// open it. The record keeps its source id and becomes an ordinary export of the transcript as it is
// now.
func (s *Store) snapshotReference(ctx context.Context, rec exportRecord) (exportRecord, error) {
	ref, transcript, err := s.putTranscript(ctx, rec.Target)
	if err != nil {
		return rec, err
	}
	name := transcriptName(rec.Resource, transcript.Conversation.Generation, transcript.Conversation.HeadID)
	_, path, err := retainedViewPath(filepath.Dir(s.objects.Root), ref.Digest, name)
	if err != nil {
		return rec, err
	}
	rec.Referenced, rec.Digest, rec.Media, rec.Size, rec.Path, rec.Created = false, ref.Digest, ref.MediaType, ref.Size, path, time.Now().UTC()
	rec.Head, rec.Generation = string(transcript.Conversation.HeadID), transcript.Conversation.Generation
	rec.Coverage = mustJSON(map[string]any{"conversation_id": rec.Resource, "head_id": transcript.Conversation.HeadID, "generation": transcript.Conversation.Generation,
		"entry_count": len(transcript.Entries), "continuation_present": transcript.Continuation != nil, "operation_id": rec.Target.OperationID, "sequence": rec.Target.Sequence})
	s.mem.replaceReference(rec)
	s.evidenceChanged(rec.Run)
	s.noteTranscript(tallyCopied, ref.Size)
	s.log.InfoContext(ctx, "run transcript evidence exported", "run_id", rec.Run, "conversation_id", rec.Resource, "digest", ref.Digest, "bytes", ref.Size,
		"decision", "copied", "reason", "operator_opened", "source_id", rec.Source)
	return rec, nil
}

func sameTranscript(r *exportRecord, run, conversation, attempt seam.OpaqueID) bool {
	return r.Run == run && r.Kind == "transcript" && r.Resource == conversation && r.Attempt == attempt
}

// hasReference reports whether the run already references the conversation.
func (m *memory) hasReference(run, conversation, attempt seam.OpaqueID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.exports {
		if sameTranscript(r, run, conversation, attempt) && r.Referenced {
			return true
		}
	}
	return false
}

// upsertReference adds the run's reference to a conversation, or moves the head and generation of
// the one it has. It reports which happened; both false means nothing changed.
func (m *memory) upsertReference(rec *exportRecord) (created, moved bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.exports {
		if sameTranscript(r, rec.Run, rec.Resource, rec.Attempt) && r.Referenced {
			if r.Head == rec.Head && r.Generation == rec.Generation {
				return false, false
			}
			r.Head, r.Generation, r.Coverage, r.Target = rec.Head, rec.Generation, rec.Coverage, rec.Target
			return false, true
		}
	}
	m.exports = append(m.exports, rec)
	return true, false
}

// settleTranscript records the copy of a finished run's transcript, in place of the run's reference
// when it has one. It reports whether it replaced a reference.
func (m *memory) settleTranscript(rec *exportRecord) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.exports {
		if sameTranscript(r, rec.Run, rec.Resource, rec.Attempt) && r.Referenced {
			rec.ID, rec.Artifact, rec.Source = r.ID, r.Artifact, r.Source
			*r = *rec
			return true
		}
	}
	m.exports = append(m.exports, rec)
	return false
}

// replaceReference stores the copy made from a reference, found by its source id.
func (m *memory) replaceReference(rec exportRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.exports {
		if r.Source == rec.Source && r.Referenced {
			*r = rec
			return
		}
	}
}

// dropReference removes the run's reference to a conversation whose copy already exists.
func (m *memory) dropReference(run, conversation, attempt seam.OpaqueID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, r := range m.exports {
		if sameTranscript(r, run, conversation, attempt) && r.Referenced {
			m.exports = append(m.exports[:i], m.exports[i+1:]...)
			return true
		}
	}
	return false
}

// heldDigests is every object digest an export in this process names; the prune pass never removes them.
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

// What one burst of capture calls did. The evidence sweep calls CaptureRunTranscripts once per run;
// the tally turns that into one info line when the sweep goes quiet (quietGap after its last call).
const (
	tallyCopied    = "copied"
	tallyUnchanged = "reference_unchanged"
	quietGap       = 2 * time.Second
)

type transcriptTally struct {
	mu     sync.Mutex
	counts map[string]int
	bytes  int64
	timer  *time.Timer
	began  time.Time
}

func (s *Store) noteTranscript(outcome string, bytes int64) {
	t := &s.tally
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.counts == nil {
		t.counts, t.began = map[string]int{}, time.Now()
	}
	t.counts[outcome]++
	t.bytes += bytes
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(quietGap, func() {
		t.mu.Lock()
		counts, copied, since := t.counts, t.bytes, time.Since(t.began)
		t.counts, t.bytes, t.timer = nil, 0, nil
		t.mu.Unlock()
		s.log.Info("run transcript evidence pass", "copied", counts[tallyCopied], "references_created", counts["reference_created"], "references_moved", counts["reference_moved"],
			"references_unchanged", counts[tallyUnchanged], "bytes_copied", copied, "span_ms", since.Milliseconds())
	})
}
