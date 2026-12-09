package conversation

import "context"

func (f *TranscriptFiles) appendLine(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	return f.appendLineContext(context.Background(), conversationID, line)
}

func (f *TranscriptFiles) appendLineContext(ctx context.Context, conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	ref, err := f.appendLineDurable(ctx, conversationID, line)
	if err == nil {
		notifyActivityContext(ctx, conversationID)
	}
	return ref, err
}

func (f *TranscriptFiles) appendLineDurable(ctx context.Context, conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	retained, err := f.appendIndexedLine(ctx, conversationID, line)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	return transcriptRef(retained), nil
}

func transcriptRef(line transcriptFileLine) TranscriptFileRef {
	return TranscriptFileRef{TranscriptID: line.TranscriptID, EntryID: line.EntryID}
}
