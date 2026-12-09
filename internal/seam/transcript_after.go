package seam

import "context"

// TranscriptAfterReader reads a conversation's transcript without the turns a
// saved context summary already covers: the entries above floor, plus the
// newest entry at or below it (Transcript.HistoryFloor says which). A turn's
// provider request uses nothing older, so a turn never copies the whole
// transcript to build it. floor <= 0 reads every entry, as LoadTranscript does.
type TranscriptAfterReader interface {
	LoadTranscriptAfter(ctx context.Context, conversationID OpaqueID, floor int) (Transcript, error)
}
