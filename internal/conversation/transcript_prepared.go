package conversation

import (
	"context"
	"fmt"
)

// Only a writer may inspect prepared bodies before publishing their commit.
// Public message/read-reference APIs exclusively expose committed projection.
func (f *TranscriptFiles) preparedMessage(ctx context.Context, conversationID string, ref TranscriptFileRef) (Message, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, err
	}
	defer f.lockConv(conversationID, "prepared_message")()
	state, _, transcriptID, err := f.state(conversationID)
	if err != nil {
		return Message{}, err
	}
	line, ok := state.byID[ref.EntryID]
	if !ok || ref.TranscriptID != transcriptID || line.Message == nil {
		return Message{}, fmt.Errorf("prepared transcript message %s is unavailable", ref.EntryID)
	}
	return detachedMessage(line.Message)
}
