package conversation

import (
	"context"
	"time"
)

// Activity is when the conversation last took part in a turn (its newest
// message, admission or result line; fact lines such as a rename do not count)
// and how many message lines it holds. A conversation with no turn yet reports
// the zero time and zero messages.
func (f *TranscriptFiles) Activity(ctx context.Context, conversationID string) (time.Time, int, error) {
	var catalog transcriptIndexCatalog
	err := withIndexedFactRead(ctx, f, conversationID, "activity", "", 1, transcriptIndexTolerant, func(r *indexedFactRead) error {
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		return catalog.committedError()
	})
	if err != nil {
		return time.Time{}, 0, err
	}
	return catalog.LastTurn.UTC(), catalog.MessageCount, nil
}

// stateActivity reads Activity from the kept projection: a message counts
// once a result committed it, and each committed message line is one entry.
func stateActivity(conversationID string, state *transcriptFileState) (time.Time, int, error) {
	projection := state.committedOf(conversationID)
	if projection.err != nil {
		return time.Time{}, 0, projection.err
	}
	return projection.lastTurn.UTC(), len(projection.p.entries), nil
}
