package conversation

import (
	"bytes"
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reserveInterruptSubmission owns the item identity until the lifecycle writer
// can validate and save it. A replay can wait for that writer but cannot signal
// a different operation. The dispatch journal proves the live target without
// reading the transcript that the writer may hold.
func (s *Store) reserveInterruptSubmission(ctx context.Context, cmd *seam.InboxSubmit, identity []byte) (*inboxSubmissionAttempt, bool, error) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	id := cmd.ItemID
	if old := f.inbox[id]; old != nil {
		if old.rehome != nil {
			return nil, false, inboxRehomeStatus(old.rehome)
		}
		if old.item.ConversationID != cmd.ConversationID || !bytes.Equal(old.requestIdentity, identity) {
			return nil, false, inboxIdentityConflict()
		}
		return nil, false, nil
	}
	if old := f.inboxSubmissions[id]; old != nil {
		if old.interrupt == nil || old.item.ConversationID != cmd.ConversationID || !bytes.Equal(old.requestIdentity, identity) {
			return nil, false, inboxIdentityConflict()
		}
		return nil, false, journalError(seam.CodeConversationBusy, "inbox_item_submitting", "This message is still being queued.")
	}
	retry, retried := f.interruptRetries[id]
	if f.rehomeAttempts[id] != nil || f.live[id] != nil || f.wakes[id] != nil {
		return nil, false, inboxIdentityConflict()
	}
	if retried {
		if retry.item.ConversationID != cmd.ConversationID || !bytes.Equal(retry.requestIdentity, identity) {
			return nil, false, inboxIdentityConflict()
		}
		cmd.InterruptOperationID = retry.item.InterruptOperationID
		cmd.FallbackBinding = retry.interrupt.FallbackBinding
		cmd.FallbackRouteModel = retry.interrupt.FallbackRouteModel
		cmd.OnQueued = nil
	}
	pending := &inboxSubmissionAttempt{
		item: seam.InboxItem{ItemID: id, ConversationID: cmd.ConversationID, Content: cmd.Content,
			InterruptOperationID: cmd.InterruptOperationID, Origin: "operator", State: seam.InboxStatePending},
		principal: cmd.Endpoint.PrincipalID, mode: cmd.Mode, requestIdentity: identity,
		interrupt: &seam.InboxSubmit{FallbackBinding: cmd.FallbackBinding, FallbackRouteModel: cmd.FallbackRouteModel},
	}
	if f.inboxSubmissions == nil {
		f.inboxSubmissions = make(map[seam.OpaqueID]*inboxSubmissionAttempt)
	}
	f.inboxSubmissions[id] = pending
	return pending, retried, nil
}

// signalReservedInterrupt runs outside the inbox lock. The item is visible to
// the goal's terminal read while the exact turn is being cancelled.
//
// It releases the item before its queue line is written only when the exact
// turn it interrupts is running now (the dispatch journal says so). Otherwise
// it returns false and SubmitInbox stores the item first, checking retained
// identities there (checkRetainedInboxIdentity).
func (s *Store) signalReservedInterrupt(ctx context.Context, cmd *seam.InboxSubmit, pending *inboxSubmissionAttempt) (bool, error) {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return false, err
	}
	if cmd.OnQueued == nil {
		return false, nil
	}
	target, liveTarget := dispatchIntentFor(string(cmd.InterruptOperationID))
	if !liveTarget || !target.Active || target.ConversationID != string(cmd.ConversationID) {
		return false, nil
	}
	// The once-per-host cut has its own lifetime. Early release must not
	// acquire a transcript lock that the target turn could already hold.
	cut := files.loadedIndexedInboxCut(string(cmd.ConversationID))
	if cut != nil {
		if err := cut.check(cmd.ItemID); err != nil {
			return false, err
		}
	} else {
		// Compatibility until the indexed writer installs the first-open cut.
		state := files.openState(string(cmd.ConversationID))
		if state == nil {
			s.log.Info("conversation.inbox.interrupt_not_released_early", "module", "conversation",
				"conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "target_operation_id", cmd.InterruptOperationID,
				"cause", "retained_inbox_cut_unavailable")
			return false, nil
		}
		if err := state.checkLoadedInboxIdentity(cmd.ItemID); err != nil {
			return false, err
		}
	}
	f := s.flight()
	f.mu.Lock()
	if f.appending == nil {
		f.appending = make(map[seam.OpaqueID]seam.InboxItem)
	}
	f.appending[cmd.ItemID] = pending.item
	f.mu.Unlock()
	if err := s.checkExactInboxTarget(ctx, cmd); err != nil {
		return false, err
	}
	onQueued := cmd.OnQueued
	cmd.OnQueued = nil
	onQueued()
	s.log.Info("conversation.inbox.interrupt_released_before_storage", "module", "conversation",
		"conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "target_operation_id", cmd.InterruptOperationID,
		"cause", "exact_live_dispatch_and_reserved_item")
	return true, nil
}

func (s *Store) releaseInterruptSubmission(pending *inboxSubmissionAttempt, remember bool) {
	defer announceQuietChange()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	id := pending.item.ItemID
	delete(f.inboxSubmissions, id)
	delete(f.appending, id)
	if !remember || f.inbox[id] != nil {
		delete(f.interruptRetries, id)
		return
	}
	if f.interruptRetries == nil {
		f.interruptRetries = make(map[seam.OpaqueID]*inboxSubmissionAttempt)
	}
	f.interruptRetries[id] = pending
}

func (s *Store) checkExactInboxTarget(ctx context.Context, cmd *seam.InboxSubmit) error {
	if rolloverSettlementPending(cmd.ConversationID) {
		return inboxRehomePending()
	}
	rollover, err := s.ReadContextSuccessor(ctx, cmd.ConversationID)
	if err != nil {
		return err
	}
	if rollover.Phase == "committed" {
		return admissionConflict("inbox_context_ended", "This conversation has ended. Open the new conversation to send your message.")
	}
	current, err := s.CurrentSendAttachment(ctx, cmd.Endpoint, cmd.ConversationID)
	if err != nil {
		return err
	}
	// The attachment resolved at page ingress is an observation, as for a plain
	// send: a chat closed and reopened since then sends on the current one.
	if current.AttachmentID != cmd.AttachmentID {
		s.log.Info("conversation.inbox.attachment_rebound", "module", "conversation",
			"conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "mode", cmd.Mode,
			"ingress_attachment_id", cmd.AttachmentID, "current_attachment_id", current.AttachmentID,
			"current_attachment_revision", current.AttachmentRevision, "cause", "conversation_reopened",
			"effect", "the message is sent on the chat's current attachment")
	}
	cmd.AttachmentCoordinate = current
	return nil
}
