package conversation

import (
	"context"
	"encoding/json"
	"fmt"
)

func (f *TranscriptFiles) appendLineContext(ctx context.Context, conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	ref, err := f.appendLineDurable(conversationID, line)
	if err == nil {
		notifyActivityContext(ctx, conversationID)
	}
	return ref, err
}

// appendLineDurable appends the line without publishing state signals. A write
// that failed leaves the file as it was, so the caller's retry is a plain new
// append; a Sync that failed after the write succeeded is retried in the
// background (writeTranscriptBytes) and is not an error here.
func (f *TranscriptFiles) appendLineDurable(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	ref, err := f.appendLineLocked(conversationID, line)
	return ref, err
}

// appendLineLocked writes one line at the end of the conversation's file, the
// way Claude Code appends to a session: the file is not read first and the
// line is not checked against the lines before it. A read window the cache
// holds gets the line too.
func (f *TranscriptFiles) appendLineLocked(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	defer f.lockConv(conversationID, "append")()
	return f.appendLineHeld(conversationID, line, nil)
}

// appendLineHeld is appendLineLocked for a caller that holds the
// conversation's lock. The line also goes into state, or into the cached read
// window when state is nil.
func (f *TranscriptFiles) appendLineHeld(conversationID string, line transcriptFileLine, state *transcriptFileState) (TranscriptFileRef, error) {
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	line.Version, line.TranscriptID, line.ConversationID = transcriptFileVersion, transcriptID, conversationID
	data, err := json.Marshal(line)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("encode conversation transcript entry: %w", err)
	}
	// Cache the bytes we own, never caller-owned nested slices or pointers.
	var retained transcriptFileLine
	if err := json.Unmarshal(data, &retained); err != nil {
		return TranscriptFileRef{}, err
	}
	at, err := f.writeTranscriptBytes(conversationID, path, line.EntryID, append(data, '\n'))
	if err != nil {
		return TranscriptFileRef{}, &TranscriptAppendError{conversationID, line.EntryID, err}
	}
	if line.Kind == "result" {
		f.noteResults(conversationID, []transcriptFileLine{line})
	}
	if state == nil {
		state = f.openState(conversationID)
	}
	retained.offset = at
	if state != nil {
		state.byID[line.EntryID] = retained
		state.ordered = append(state.ordered, retained)
		f.chargeAppended(conversationID, state, int64(len(data))+1)
	}
	return transcriptRef(line), nil
}

// transcriptRef addresses a cached line.
func transcriptRef(line transcriptFileLine) TranscriptFileRef {
	return TranscriptFileRef{TranscriptID: line.TranscriptID, EntryID: line.EntryID}
}
