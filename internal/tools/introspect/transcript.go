package introspect

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TranscriptLoader is the reusable canonical transcript seam. The concrete
// conversation store and future SQL-backed readers can satisfy it directly.
type TranscriptLoader interface {
	ReadDiagnosticThinking(context.Context, seam.OpaqueID, seam.OpaqueID, []int, int, int, int) (map[int]seam.TranscriptEntry, int, int, int, string, error)
}

type TranscriptReader struct{ Store TranscriptLoader }

func (r TranscriptReader) Read(ctx context.Context, id, operation seam.OpaqueID) ([]Turn, error) {
	window, err := r.readWindow(ctx, id, operation, thinkingSelection{width: maxTurnsPerRead})
	return window.ordered(), err
}

func (r TranscriptReader) readWindow(ctx context.Context, id, operation seam.OpaqueID, q thinkingSelection) (thinkingWindow, error) {
	if r.Store == nil {
		return thinkingWindow{}, nil
	}
	entries, total, activeStart, activeCount, fingerprint, err := r.Store.ReadDiagnosticThinking(ctx, id, operation, q.turns, q.before, q.width, q.skip)
	if err != nil {
		return thinkingWindow{}, err
	}
	window := thinkingWindow{turns: make(map[int]Turn), total: total, activeStart: activeStart, activeCount: activeCount, fingerprint: fingerprint}
	for first, entry := range entries {
		for offset, turn := range entryTurns(entry) {
			window.turns[first+offset] = turn
		}
	}
	return window, nil
}

func entryTurns(entry seam.TranscriptEntry) []Turn {
	interrupted := entry.PartialCommitted || entry.Outcome == seam.OutcomeFailed || entry.Outcome == seam.OutcomeCancelled || entry.Outcome == seam.OutcomeInterrupted
	if entry.WorkingTurns != nil {
		return fromWorkingSequence(entry.WorkingTurns, string(entry.OperationID), interrupted)
	}
	key := string(entry.OperationID)
	if key == "" {
		key = fmt.Sprintf("transcript:%d", entry.ConversationGeneration)
	}
	return []Turn{{Key: key + "/response", Input: entry.Input, Response: entry.Response, Interrupted: interrupted}}
}
