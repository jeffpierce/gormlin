package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Read queued, claimed and withdrawn items from the retained chat window.
func (s *Store) strictInboxClaimHistory(ctx context.Context, id seam.OpaqueID, factName string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, err := s.archiveTranscriptView(id)
	if isConversationMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer files.lockConv(string(id), "inbox_claim_history")()
	state, _, _, err := files.state(string(id))
	if err != nil {
		return nil, err
	}
	var out []json.RawMessage
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factName {
			out = append(out, append(json.RawMessage(nil), line.Value...))
		}
	}
	return out, nil
}
