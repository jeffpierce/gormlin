package conversation

import (
	"context"
	"encoding/json"
	"sort"
)

// Lines returns a stable ordered view for standalone inspection.
func (f *TranscriptFiles) Lines(ctx context.Context, conversationID string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.lockConv(conversationID, "lines")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	lines := append([]transcriptFileLine(nil), state.ordered...)
	sortTranscriptLines(lines)
	out := make([]json.RawMessage, len(lines))
	for i, line := range lines {
		out[i], err = json.Marshal(line)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func sortTranscriptLines(lines []transcriptFileLine) {
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].ConversationGeneration != lines[j].ConversationGeneration {
			return lines[i].ConversationGeneration < lines[j].ConversationGeneration
		}
		if lines[i].Kind != lines[j].Kind {
			return lines[i].Kind < lines[j].Kind
		}
		return lines[i].EntryID < lines[j].EntryID
	})
}
