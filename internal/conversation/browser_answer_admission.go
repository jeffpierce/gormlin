package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BrowserAnswerDispatch is the admission snapshot used by Browser answer
// metadata. The dispatch journal is the admission authority.
type BrowserAnswerDispatch struct {
	Accepted seam.Accepted
}

// ReadBrowserAnswerDispatch reads accepted provenance and dispatch presence
// the dispatch journal. found=false means the journal has no entry for the
// operation (terminal operations are handled by the caller), while
// a found entry may still be queued, held, or uncertain and must remain
// recoverable by the caller.
func ReadBrowserAnswerDispatch(ctx context.Context, operationID seam.OpaqueID) (BrowserAnswerDispatch, bool, error) {
	var out BrowserAnswerDispatch
	facts, err := readDispatchFacts(ctx, operationID)
	if err != nil || !facts.Found {
		return out, false, err
	}
	accepted, _, err := readAcceptedDispatch(ctx, operationID)
	if err != nil {
		return out, true, err
	}
	out = BrowserAnswerDispatch{Accepted: accepted}
	return out, true, nil
}
