package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	mergeWakeTransferred  = "prior_wake_withdrawn_for_transfer"
	mergeWakePriorClaim   = "prior_wake_claim_irrevocable"
	mergeWakePriorUnknown = "prior_wake_claim_unconfirmed"
)

// The replacement preparation is also the receipt retiring a pending wake.
// It is saved in the goal's chain before the replacement can become runnable.
type mergeWakeTransfer struct {
	NotificationID      seam.OpaqueID `json:"notification_id"`
	TagOperationID      seam.OpaqueID `json:"tag_operation_id"`
	PriorItemID         seam.OpaqueID `json:"prior_item_id"`
	PriorConversationID seam.OpaqueID `json:"prior_conversation_id"`
	Disposition         string        `json:"disposition"`
}

type jobWakeReplay struct {
	prepared           *jobWakeFact
	published          *seam.JobResultPublication
	claimed, withdrawn bool
	disposition        string
}

func (s *Store) readJobWakeReplay(ctx context.Context, ids []seam.OpaqueID, id seam.OpaqueID) (jobWakeReplay, error) {
	prepared, published, claimed, withdrawn, err := s.jobWakeHistory(ctx, ids, id)
	return jobWakeReplay{prepared: prepared, published: published, claimed: claimed, withdrawn: withdrawn}, err
}

func (r jobWakeReplay) publication() seam.JobResultPublication {
	if r.published != nil {
		return *r.published
	}
	return *r.prepared.Publication
}

func (s *Store) transferMergeWake(ctx context.Context, producer *WorkProducer, requested seam.WakeCreateCommand, current seam.ConversationCoordinate, chain []seam.OpaqueID, attribution MergeWakeAttribution, qualify MergeWakeQualifier) (seam.WakeCreateCommand, jobWakeReplay, *mergeWakeTransfer, error) {
	tag := attribution.TagOperationID
	digest := sha256.Sum256([]byte("dag.merge_conflict.transfer\x00" + string(requested.CommandID) + "\x00" + string(tag)))
	replacementID := seam.OpaqueID(hex.EncodeToString(digest[:]))
	replacement, err := s.readJobWakeReplay(ctx, chain, replacementID)
	if err != nil {
		return requested, replacement, nil, err
	}
	if replacement.prepared != nil {
		receipt := replacement.prepared.Transfer
		if receipt == nil || receipt.NotificationID != requested.CommandID || receipt.TagOperationID != tag ||
			receipt.PriorItemID == "" || receipt.PriorConversationID == "" ||
			(receipt.Disposition != mergeWakeTransferred && receipt.Disposition != mergeWakePriorClaim && receipt.Disposition != mergeWakePriorUnknown) {
			return requested, replacement, nil, admissionConflict("merge_wake_transfer_identity", "The retained merge wake transfer does not match the saved goal tag.")
		}
		return transferWakeCommand(requested, replacementID, receipt), replacement, receipt, nil
	}

	previous, previousChain, err := s.jobWakeChain(ctx, attribution.Previous, readHistoricalCoordinate)
	if err != nil {
		return requested, jobWakeReplay{}, nil, err
	}
	for _, id := range previousChain {
		if !slices.Contains(chain, id) {
			chain = append(chain, id)
		}
	}
	old, err := s.readJobWakeReplay(ctx, chain, requested.CommandID)
	if err != nil || old.prepared == nil || old.prepared.Command.Source.ConversationID == requested.Source.ConversationID {
		return requested, old, nil, err
	}
	wake := old.publication().Wake
	identity := producer.identity
	identity.ConversationID = attribution.Previous.ConversationID
	identity.StandingAgentID = attribution.Previous.StandingAgentID
	if wake.Producer != identity || old.prepared.Command.Source != attribution.Previous {
		return requested, old, nil, admissionConflict("merge_wake_transfer_identity", "The retained merge wake does not belong to the run's submitting owner.")
	}
	if old.withdrawn {
		old.disposition = "withdrawn"
		return requested, old, nil, nil
	}

	// Freeze precisely this old row. A claim that reached its qualification
	// check can still abort. Let its normal claim/abort path settle first.
	f := s.flight()
	f.mu.Lock()
	row := f.inbox[wake.WorkOriginID]
	var revision int64
	if row != nil {
		row.parkedMergeWake = true
		if inboxClaimStuck(row.claim) {
			s.releaseStuckInboxClaimLocked(ctx, f, row.claim)
		}
		if mergeWakeClaimLive(row) {
			f.mu.Unlock()
			return requested, old, nil, mergeWakeTransferBusy()
		}
		revision = row.item.Revision
	}
	f.mu.Unlock()
	if err := qualify(ctx, current); err != nil {
		return requested, old, nil, err
	}
	// A claim or a withdrawal may have landed between our initial history
	// read and the fence. Read again before deciding what the old item can do.
	old, err = s.readJobWakeReplay(ctx, chain, requested.CommandID)
	if err != nil {
		return requested, old, nil, err
	}
	if old.prepared == nil || old.prepared.ItemID != wake.WorkOriginID {
		return requested, old, nil, admissionConflict("merge_wake_transfer_identity", "The previous wake changed while transferring its ownership.")
	}
	if old.withdrawn {
		old.disposition = "withdrawn"
		return requested, old, nil, nil
	}

	disposition := mergeWakeTransferred
	f.mu.Lock()
	if f.inbox[wake.WorkOriginID] != row || (row != nil && (row.item.Revision != revision || mergeWakeClaimLive(row))) {
		f.mu.Unlock()
		return requested, old, nil, mergeWakeTransferBusy()
	}
	if old.claimed {
		disposition = mergeWakePriorUnknown
		if row != nil && row.item.OperationID != "" {
			disposition = mergeWakePriorClaim
		}
		if previous.ConversationID == current.ConversationID {
			f.mu.Unlock()
			old.disposition = "claimed"
			return requested, old, nil, nil
		}
	} else if row != nil && row.item.OperationID != "" {
		f.mu.Unlock()
		return requested, old, nil, admissionConflict("merge_wake_prior_claim_unrecorded", "The previous wake has a live delivery without a confirmed claim receipt.")
	}
	if row != nil && row.item.State == "pending" {
		// Retire only after the fence and exact receipt check. If preparation
		// fails, the run's saved tag still owes the same transfer on retry.
		row.item.State, row.item.Cause, row.item.Revision = "removed", "merge_wake_owner_transferred", revision+1
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(row.item.ConversationID), 0)
	}
	f.mu.Unlock()

	receipt := &mergeWakeTransfer{NotificationID: requested.CommandID, TagOperationID: tag,
		PriorItemID: wake.WorkOriginID, PriorConversationID: wake.Destination.ConversationID, Disposition: disposition}
	return transferWakeCommand(requested, replacementID, receipt), jobWakeReplay{}, receipt, nil
}

func mergeWakeClaimLive(row *inboxRecord) bool {
	return row.mutating || row.claim != nil || row.rehome != nil || (row.mergeWakeAbort != nil && row.mergeWakeAbort.settling)
}

func mergeWakeTransferBusy() error {
	return admissionConflict("merge_wake_prior_claim_unsettled", "The prior merge wake is still settling its exact inbox claim or move.")
}

func transferWakeCommand(cmd seam.WakeCreateCommand, id seam.OpaqueID, transfer *mergeWakeTransfer) seam.WakeCreateCommand {
	cmd.CommandID = id
	if transfer.Disposition != mergeWakeTransferred {
		// The old turn may have produced a resolution commit. Only this goal
		// owner can use the hold now, and the exact hold can be consumed once.
		cmd.Input.Blocks = append(seam.TextContent("Ownership of this merge hold moved to this goal after the previous wake was claimed. "+
			"The previous turn may have started work. Read the exact hold first and check for an existing resolution commit before making one.").Blocks, cmd.Input.Blocks...)
	}
	return cmd
}
