package conversation

import (
	"context"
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
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	defer f.lockConv(string(id), "prime_mutation_provenance")()
	state, _, _, err := f.state(string(id))
	if err != nil {
		return false, "", err
	}
	if len(state.ordered) == 0 {
		return false, "", errors.New("conversation transcript is empty")
	}
	// The assignment can leave the job roster, but its accepted work remains
	// in the transcript. It still identifies the conversation as delegated.
	for _, line := range state.ordered {
		if line.Kind == "admission" && line.Origin != nil && line.Origin.Work != nil {
			work := line.Origin.Work
			if work.OriginKind != "wake" || work.Producer.Kind == seam.DAGRunWorkProducerKind {
				return true, "", nil
			}
		}
	}
	var rollover rolloverFact
	found, err := readStateFact(string(id), state, factRollover, &rollover)
	if err != nil || !found {
		return false, "", err
	}
	if err := rolloverLinkReadable(id, rollover.View); err != nil {
		return false, "", err
	}
	return false, rollover.View.Predecessor.ConversationID, nil
}
