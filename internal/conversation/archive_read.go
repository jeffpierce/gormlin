// archive_read.go owns the one live-then-archive read: a retained record (a Jobs run's parent, its transcript
// evidence) may name a conversation the operator has since archived, so a "missing" live read goes on to
// transcripts/archive/. Both historical reads (readHistoricalCoordinate, Store.LoadHistoricalTranscript) use it.

package conversation

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// isConversationMissing reports whether err says the conversation has no active transcript, in either of the two
// shapes this package produces: a NotFoundError from the transcript files, or a typed CodeConversationMissing.
func isConversationMissing(err error) bool {
	var notFound *NotFoundError
	var typed seam.TypedError
	return errors.As(err, &notFound) || (errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing)
}

// fromArchive continues a live read whose error was "missing" against the archive view. Any other live outcome is
// returned unchanged. An archive that cannot be opened is reported as itself, wrapping its cause, so a broken
// transcripts/archive/ is never mistaken for a deleted conversation. A conversation absent from the archive too
// returns the live "missing" error unchanged.
func fromArchive[T any](live T, liveErr error, files func() (*TranscriptFiles, error), read func(*TranscriptFiles) (T, error)) (T, error) {
	if liveErr == nil || !isConversationMissing(liveErr) {
		return live, liveErr
	}
	all, err := files()
	if err != nil {
		return live, fmt.Errorf("conversation: archived read could not open the transcript files: %w", err)
	}
	view, err := all.archiveView()
	if err != nil {
		return live, fmt.Errorf("conversation: archived read could not open transcripts/archive: %w", err)
	}
	out, err := read(view)
	var notFound *NotFoundError
	if errors.As(err, &notFound) {
		return live, liveErr
	}
	return out, err
}
