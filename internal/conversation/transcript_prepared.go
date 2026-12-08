package conversation

import (
	"context"
	"fmt"
)

// Only a writer may inspect prepared bodies before publishing their commit.
// Public message/read-reference APIs exclusively expose committed projection.
func (f *TranscriptFiles) preparedMessage(ctx context.Context, conversationID string, ref TranscriptFileRef) (Message, error) {
	if w, _ := ctx.Value(transcriptWriterKey{}).(*transcriptIndexWriter); w != nil && w.files == f && w.id == conversationID {
		line, found, err := w.lookup(ctx, ref.EntryID)
		if err != nil {
			return Message{}, err
		}
		if !found || line.TranscriptID != ref.TranscriptID || line.Message == nil {
			return Message{}, fmt.Errorf("prepared transcript message %s is unavailable", ref.EntryID)
		}
		return detachedMessage(line.Message)
	}
	if transcriptEvidenceIndexReady {
		return indexedPreparedMessage(ctx, f, conversationID, ref)
	}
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

func indexedPreparedMessage(ctx context.Context, reader transcriptIndexReader, conversationID string, ref TranscriptFileRef) (Message, error) {
	var message Message
	err := readTranscriptEvidence(ctx, reader, conversationID, "prepared_message", transcriptIndexTolerant, func(read *transcriptEvidenceRead) error {
		if ref.TranscriptID != read.pin.Metadata().Binding.Identity.TranscriptID {
			return fmt.Errorf("prepared transcript message %s is unavailable", ref.EntryID)
		}
		loc, ok, err := read.locate(ctx, ref.EntryID)
		if err != nil {
			return err
		}
		if !ok || loc.Kind != "message" {
			return fmt.Errorf("prepared transcript message %s is unavailable", ref.EntryID)
		}
		line, err := read.line(ctx, loc)
		if err != nil {
			return err
		}
		message, err = detachedMessage(line.Message)
		return err
	})
	if err != nil {
		return Message{}, err
	}
	return message, nil
}
