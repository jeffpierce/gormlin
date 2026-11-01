package introspect

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TranscriptLoader is the reusable canonical transcript seam. The concrete
// conversation store and future SQL-backed readers can satisfy it directly.
type TranscriptLoader interface {
	LoadTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error)
}

type TranscriptReader struct{ Store TranscriptLoader }

func (r TranscriptReader) Read(ctx context.Context, id, _ seam.OpaqueID) ([]Turn, error) {
	if r.Store == nil {
		return nil, nil
	}
	transcript, err := r.Store.LoadTranscript(ctx, id)
	if err != nil {
		return nil, err
	}
	turns := make([]Turn, 0, len(transcript.Entries))
	for _, entry := range transcript.Entries {
		interrupted := entry.PartialCommitted || entry.Outcome == seam.OutcomeFailed || entry.Outcome == seam.OutcomeCancelled || entry.Outcome == seam.OutcomeInterrupted
		if entry.WorkingTurns != nil {
			turns = append(turns, fromWorkingSequence(entry.WorkingTurns, string(entry.OperationID), interrupted)...)
			continue
		}
		key := string(entry.OperationID)
		if key == "" {
			key = fmt.Sprintf("transcript:%d", entry.ConversationGeneration)
		}
		turns = append(turns, Turn{Key: key + "/response", Input: entry.Input, Response: entry.Response, Interrupted: interrupted})
	}
	return turns, nil
}
