package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) inboxDeliveryWrite(ctx context.Context, r *inboxRecord, item seam.InboxItem, state seam.InboxState, cause string) func() error {
	switch state {
	case seam.InboxStateFailed, seam.InboxStateCancelled, seam.InboxStateRemoved:
		return func() error { return s.persistInboxDelivery(ctx, item, r.replay) }
	case seam.InboxStatePending:
		if id := r.deliveryClaimID; id != "" {
			return func() error { return s.abortHeldInboxClaim(ctx, item, id) }
		}
	}
	return nil
}

// An item put back to pending never reached the model: a goal held it, no
// request carried it, or the provider refused the one that did. Match
// the original claim so source recovery can replay it after a restart.
func (s *Store) abortHeldInboxClaim(ctx context.Context, item seam.InboxItem, claim seam.OpaqueID) error {
	if item.Origin == seam.InboxOriginGoal {
		files, err := settledFiles(s.transcriptFiles)
		if err != nil {
			return err
		}
		return files.AppendFact(ctx, string(item.ConversationID), goalWakeFactName, goalWakeFact{
			Phase: "claim_aborted", ItemID: item.ItemID, Operation: item.OperationID, ClaimID: claim,
			Boundary: item.Boundary, Sequence: item.Sequence,
		})
	}
	return s.appendJobWakeFact(ctx, item.ConversationID, jobWakeFact{
		Phase: "claim_aborted", ItemID: item.ItemID, OperationID: item.OperationID, ClaimID: claim,
		Boundary: item.Boundary, Sequence: item.Sequence,
	})
}
