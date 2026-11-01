package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// acceptedInboxItems is the inbox batch an operation was accepted with. The
// user message keeps it so history shows each item as itself (a worker result
// card, a job result) instead of the labeled text the provider was sent; the
// next turn's context relabels from the same items. An operation with no
// in-process acceptance (recovery adoption) carries no batch.
func acceptedInboxItems(operationID seam.OpaqueID) ([]seam.InboxItem, error) {
	in, ok := dispatchIntentFor(string(operationID))
	if !ok || in.AcceptedJSON == "" {
		return nil, nil
	}
	var accepted seam.Accepted
	if err := json.Unmarshal([]byte(in.AcceptedJSON), &accepted); err != nil {
		return nil, fmt.Errorf("conversation: read accepted inbox batch for %s: %w", operationID, err)
	}
	return accepted.InboxItems, nil
}
