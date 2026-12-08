package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// IsDelegatedConversation checks whether a turn's conversation belongs to
// delegated work, including an inbox turn or a committed context successor.
// Only protected tool writes need this read. An unreadable lineage denies the
// write rather than inferring primary authority from a missing work stamp.
func (s *Store) IsDelegatedConversation(ctx context.Context, id seam.OpaqueID) (bool, error) {
	seen := make(map[seam.OpaqueID]bool)
	for id != "" && !seen[id] {
		seen[id] = true
		// A fresh assignment might have no accepted work in its transcript.
		if child, err := childConversation(ctx, id); err != nil || child {
			return child, err
		}
		files, err := s.archiveTranscriptView(id)
		if err != nil {
			return false, err
		}
		child, predecessor, err := files.delegatedTranscript(ctx, id)
		if err != nil || child || predecessor == "" {
			return child, err
		}
		id = predecessor
	}
	return false, errors.New("invalid delegated conversation lineage")
}

func (f *TranscriptFiles) delegatedTranscript(ctx context.Context, id seam.OpaqueID) (bool, seam.OpaqueID, error) {
	var delegated bool
	var foundRollover bool
	var predecessor seam.OpaqueID
	err := readTranscriptEvidence(ctx, f, string(id), "prime_mutation_provenance", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		if read.pin.Metadata().Binding.LastOrdinal == 0 {
			return errors.New("conversation transcript is empty")
		}
		// Old accepted work remains evidence after it leaves the live roster.
		if err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "admission"}, func(loc transcriptIndexLocator) (bool, error) {
			line, err := read.line(ctx, loc)
			if err != nil {
				return false, err
			}
			if line.Origin != nil && line.Origin.Work != nil {
				work := line.Origin.Work
				delegated = work.OriginKind != "wake" || work.Producer.Kind == seam.DAGRunWorkProducerKind
			}
			return !delegated, nil
		}); err != nil || delegated {
			return err
		}
		// Absence of a delegated admission is meaningful only at a strict cut.
		if err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByFact, Key: factRollover, NewestFirst: true, Limit: 1}, func(loc transcriptIndexLocator) (bool, error) {
			line, err := read.line(ctx, loc)
			if err != nil {
				return false, err
			}
			var rollover rolloverFact
			if err := json.Unmarshal(line.Value, &rollover); err != nil {
				return false, err
			}
			if err := rolloverLinkReadable(id, rollover.View); err != nil {
				return false, err
			}
			foundRollover = true
			predecessor = rollover.View.Predecessor.ConversationID
			return false, nil
		}); err != nil {
			return err
		}
		if foundRollover && predecessor == "" {
			return errors.New("conversation rollover predecessor is unavailable")
		}
		return nil
	})
	return delegated, predecessor, err
}
