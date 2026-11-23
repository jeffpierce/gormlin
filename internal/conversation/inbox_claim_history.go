package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A missing or torn history cannot prove that an earlier delivery was never
// claimed. Retained predecessors may be in either transcript home.
func (s *Store) strictInboxClaimHistory(ctx context.Context, id seam.OpaqueID, factName string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, err := s.archiveTranscriptView(id)
	if err != nil {
		return nil, err
	}
	defer files.lockConv(string(id), "inbox_claim_history")()
	if files.isUncertain(string(id)) {
		return nil, fmt.Errorf("claim history for %s has an uncertain write", id)
	}
	path, transcriptID, err := files.path(string(id))
	if err != nil {
		return nil, err
	}
	state, err := readTranscriptFile(path, string(id), transcriptID, true)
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
