package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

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
	if err = files.AppendFact(ctx, string(conversation), jobResultWakeFact, fact); err != nil {
		confirmed, reconcileErr := reconcileTranscriptFact(ctx, string(conversation), jobResultWakeFact, fact, err, files)
		if reconcileErr != nil {
			return reconcileErr
		}
		if !confirmed {
			return err
		}
	}
	return nil
}

func (s *Store) supersedeJobWake(ctx context.Context, item seam.InboxItem) error {
	if item.Origin != "job" {
		return nil
	}
	return s.appendJobWakeFact(ctx, item.ConversationID, jobWakeFact{Phase: "withdrawn", ItemID: item.ItemID})
}

// jobWakeHistory reads strictly: a torn tail can contain a claim and cannot
// be treated as proof that a wake was never handed off.
func (s *Store) jobWakeHistory(ctx context.Context, ids []seam.OpaqueID, resultID seam.OpaqueID) (*jobWakeFact, *seam.JobResultPublication, bool, bool, error) {
	var prepared *jobWakeFact
	var published *seam.JobResultPublication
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
				if fact.ResultID != resultID {
					continue
				}
				if fact.Publication == nil || fact.Command == nil || fact.ItemID == "" || fact.Publication.ResultID != resultID ||
					fact.Publication.Wake.WorkOriginID != fact.ItemID || fact.Command.CommandID != resultID || fact.Command.InboxOrigin != "job" ||
					fact.Command.Destination.ConversationID != id || fact.Publication.Wake.Destination != fact.Command.Destination || fact.Publication.Wake.Source != fact.Command.Source {
					return nil, nil, false, false, fmt.Errorf("job wake preparation identity is invalid")
				}
				if prepared != nil && !reflect.DeepEqual(*prepared, fact) {
					return nil, nil, false, false, fmt.Errorf("conflicting job wake preparations")
				}
				copy := fact
				prepared = &copy
			case "published":
				if fact.ResultID != resultID {
					continue
				}
				if fact.Publication == nil || fact.Publication.ResultID != resultID || fact.ItemID != fact.Publication.Wake.WorkOriginID {
					return nil, nil, false, false, fmt.Errorf("job wake publication identity is invalid")
				}
				if published != nil && !reflect.DeepEqual(*published, *fact.Publication) {
					return nil, nil, false, false, fmt.Errorf("conflicting job wake publications")
				}
				copy := *fact.Publication
				published = &copy
			}
		}
	}
	if prepared == nil {
		if published != nil {
			return nil, nil, false, false, fmt.Errorf("job wake publication lacks preparation")
		}
		return nil, nil, false, false, nil
	}
	if published != nil {
		before, after := *prepared.Publication, *published
		after.Wake.Frame.ConversationSequence = before.Wake.Frame.ConversationSequence
		if !reflect.DeepEqual(before, after) {
			return nil, nil, false, false, fmt.Errorf("job wake receipt differs from preparation")
		}
	}
	claimed, withdrawn := claims.claimed(prepared.ItemID), false
	for _, id := range withdrawals {
		if id == prepared.ItemID {
			withdrawn = true
		}
	}
	return prepared, published, claimed, withdrawn, nil
}
