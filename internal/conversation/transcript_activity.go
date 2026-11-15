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
	if err := ctx.Err(); err != nil {
		return time.Time{}, 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return time.Time{}, 0, err
	}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return time.Time{}, 0, err
	}
	var last time.Time
	messages := 0
	for _, line := range state.ordered {
		if line.Kind != "message" && line.Kind != "result" && line.Kind != "admission" {
			continue
		}
		if line.Kind == "message" {
			if !projection.entries[line.EntryID] {
				continue
			}
			messages++
		}
		if line.At.After(last) {
			last = line.At
		}
	}
	return last.UTC(), messages, nil
}
