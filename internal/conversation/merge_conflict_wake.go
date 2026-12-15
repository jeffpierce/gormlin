package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MergeWakeQualifier checks the exact held DAG and, for an attributed run,
// the live goal owner. It is called outside flight.mu after asynchronous reads.
type MergeWakeQualifier func(context.Context, seam.ConversationCoordinate) error

// MergeWakeAttribution identifies the one durable tag that can replace a
// submitting conversation with an attributed goal owner.
type MergeWakeAttribution struct {
	Previous       seam.ConversationCoordinate
	TagOperationID seam.OpaqueID
}

// AdmitMergeConflictWake uses the durable job wake receipts. Its stable
// command ID belongs to one run/task/hold, and publication keeps the wake
// owed until the inbox has claimed or withdrawn that same item.
func (s *Store) AdmitMergeConflictWake(ctx context.Context, principal seam.OpaqueID, cmd seam.WakeCreateCommand, followSuccessors bool, attribution MergeWakeAttribution, qualify MergeWakeQualifier) (seam.WakeAdmission, string, error) {
	if qualify == nil {
		return seam.WakeAdmission{}, "", admissionProtocol("merge_wake_owner", "The DAG merge wake requires its exact orchestrator qualifier.")
	}
	cmd.InboxOrigin = "job"
	cmd.InboxSourceRef = "DAG merge conflict"
	identity := seam.WorkProducerIdentity{Kind: "dag.merge_conflict", ResourceID: cmd.CommandID, PrincipalID: principal,
		ConversationID: cmd.Source.ConversationID, StandingAgentID: cmd.Source.StandingAgentID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		return seam.WakeAdmission{}, "", err
	}
	publication, disposition, err := s.publishDurableJobWake(ctx, producer, cmd, followSuccessors, attribution, qualify, nil)
	return publication.Wake, disposition, err
}

func mergeWakeOperatorSequence(f *flightMemory, id seam.OpaqueID) int64 {
	var latest int64
	for _, submission := range f.inboxSubmissions {
		if item := submission.item; item.ConversationID == id && item.Origin == "operator" {
			latest = max(latest, item.ArrivalSequence)
		}
	}
	for _, item := range f.appending {
		if item.ConversationID == id {
			latest = max(latest, item.ArrivalSequence)
		}
	}
	for _, row := range f.inbox {
		if item := row.item; item.ConversationID == id && item.Origin == "operator" {
			latest = max(latest, item.ArrivalSequence)
		}
	}
	return latest
}

func (s *Store) unparkMergeWake(ctx context.Context, origin seam.OpaqueID, current seam.ConversationCoordinate, inputSequence int64, followSuccessors bool, qualify MergeWakeQualifier) error {
	f := s.flight()
	f.mu.Lock()
	row := f.inbox[origin]
	parked := row != nil && row.parkedMergeWake
	if wake := f.wakes[origin]; wake != nil && row != nil && row.item.ConversationID == current.ConversationID {
		wake.mergeQualifier = qualify
		wake.mergeFollowSuccessors = followSuccessors
	}
	f.mu.Unlock()
	if !parked {
		return nil
	}
	if err := qualify(ctx, current); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if mergeWakeOperatorSequence(f, current.ConversationID) != inputSequence {
		return generationStale("merge_wake_input_superseded")
	}
	if row == f.inbox[origin] && row.parkedMergeWake && row.item.ConversationID == current.ConversationID && row.item.State == "pending" {
		row.parkedMergeWake = false
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(current.ConversationID), 0)
	}
	return nil
}

// qualifyMergeWakeClaim runs after the claim facts have been saved and the
// flight lock was released for those writes. Claim rejection leaves the
// original row owed, with the existing claim-abort receipt written as usual.
func (s *Store) qualifyMergeWakeClaim(ctx context.Context, f *flightMemory, claim *inboxClaimAttempt, inputSequence int64) error {
	for _, id := range claim.items {
		wake := f.wakes[id]
		if wake == nil || wake.mergeQualifier == nil {
			continue
		}
		qualify := wake.mergeQualifier
		err := inboxClaimIO(ctx, f, claim, func() error {
			current, err := readCoordinate(ctx, claim.conversation)
			if err != nil {
				return err
			}
			return qualify(ctx, current)
		})
		if err != nil {
			if row := f.inbox[id]; row != nil && row.claim == claim {
				row.parkedMergeWake = true
			}
			s.log.Info("conversation.merge_wake.claim_fenced", "module", "conversation", "receipt", true, "item_id", id,
				"conversation_id", claim.conversation, "cause", admissionErrorCause(err))
			return inboxClaimBatchChanged()
		}
		if row := f.inbox[id]; row != nil && row.parkedMergeWake {
			s.log.Info("conversation.merge_wake.claim_fenced", "module", "conversation", "receipt", true, "item_id", id,
				"conversation_id", claim.conversation, "cause", "merge_wake_owner_transferred")
			return inboxClaimBatchChanged()
		}
		if mergeWakeOperatorSequence(f, claim.conversation) != inputSequence {
			s.log.Info("conversation.merge_wake.claim_fenced", "module", "conversation", "receipt", true, "item_id", id,
				"conversation_id", claim.conversation, "cause", "merge_wake_input_superseded")
			return inboxClaimBatchChanged()
		}
	}
	return nil
}
