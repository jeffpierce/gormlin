package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const jobResultWakeFact = "job_result_wake_v1"

// Job wake facts identify a preparation, its published receipt and any
// handoff. A handoff is recorded before either provider-boundary exposure.
type jobWakeFact struct {
	Phase       string                     `json:"phase"`
	ResultID    seam.OpaqueID              `json:"result_id,omitempty"`
	ItemID      seam.OpaqueID              `json:"item_id"`
	ClaimID     seam.OpaqueID              `json:"claim_id,omitempty"`
	OperationID seam.OpaqueID              `json:"operation_id,omitempty"`
	Boundary    seam.InboxBoundary         `json:"boundary,omitempty"`
	Sequence    uint64                     `json:"sequence,omitempty"`
	Command     *seam.WakeCreateCommand    `json:"command,omitempty"`
	Publication *seam.JobResultPublication `json:"publication,omitempty"`
	Transfer    *mergeWakeTransfer         `json:"merge_transfer,omitempty"`
}

func (s *Store) appendJobWakeFact(ctx context.Context, conversation seam.OpaqueID, fact jobWakeFact) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	return files.AppendFact(ctx, string(conversation), jobResultWakeFact, fact)
}

// Only source-owned job wakes (merge notifications and legacy wake facts)
// need a transcript claim or withdrawal. The ordinary queue settles its own items.
func jobWakeUsesFacts(item seam.InboxItem, replay *inboxReplay) bool {
	return item.Origin == "job" && (replay == nil || replay.Job == nil)
}

func (s *Store) supersedeJobWake(ctx context.Context, item seam.InboxItem, replay *inboxReplay) error {
	if !jobWakeUsesFacts(item, replay) {
		return nil
	}
	return s.appendJobWakeFact(ctx, item.ConversationID, jobWakeFact{Phase: "withdrawn", ItemID: item.ItemID})
}

// jobWakeHistory reads a result's wake facts along the chain. The first
// preparation of the result is used, with the first publication of its item;
// a later copy (a line written twice) is ignored.
func (s *Store) jobWakeHistory(ctx context.Context, ids []seam.OpaqueID, resultID seam.OpaqueID) (*jobWakeFact, *seam.JobResultPublication, bool, bool, error) {
	var prepared *jobWakeFact
	published := map[seam.OpaqueID]*seam.JobResultPublication{}
	var claims inboxClaimHistory
	var withdrawals []seam.OpaqueID
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, nil, false, false, err
		}
		rows, readErr := s.strictInboxClaimHistory(ctx, id, jobResultWakeFact)
		if readErr != nil {
			return nil, nil, false, false, readErr
		}
		for _, raw := range rows {
			var fact jobWakeFact
			if err := json.Unmarshal(raw, &fact); err != nil {
				return nil, nil, false, false, fmt.Errorf("job wake evidence unreadable: %w", err)
			}
			switch fact.Phase {
			case "claimed":
				claims.observe(id, fact.ItemID, fact.OperationID, fact.ClaimID, fact.Boundary, fact.Sequence, false)
			case "claim_aborted":
				claims.observe(id, fact.ItemID, fact.OperationID, fact.ClaimID, fact.Boundary, fact.Sequence, true)
			case "withdrawn":
				withdrawals = append(withdrawals, fact.ItemID)
			case "prepared":
				// Command and Publication are dereferenced by every caller
				// (publishDurableJobWake, jobWakeReplay.publication): a line
				// without them is skipped instead of panicking.
				if prepared == nil && fact.ResultID == resultID && fact.Command != nil && fact.Publication != nil {
					copy := fact
					prepared = &copy
				}
			case "published":
				if published[fact.ItemID] == nil && fact.ResultID == resultID && fact.Publication != nil {
					copy := *fact.Publication
					published[fact.ItemID] = &copy
				}
			}
		}
	}
	if prepared == nil {
		// Nothing to replay: a publication without its preparation is ignored
		// and the result is prepared again.
		return nil, nil, false, false, nil
	}
	claimed, withdrawn := claims.claimed(prepared.ItemID), false
	for _, id := range withdrawals {
		if id == prepared.ItemID {
			withdrawn = true
		}
	}
	return prepared, published[prepared.ItemID], claimed, withdrawn, nil
}
