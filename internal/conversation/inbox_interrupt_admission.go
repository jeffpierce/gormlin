package conversation

import (
	"bytes"
	"context"
	"time"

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
// It cancels the exact turn the item interrupts before SubmitInbox stores the
// item only when that turn is running now (the dispatch journal says so), and
// only after the item's queued line is in the inbox queue log: a line that did
// not save refuses the message and cancels nothing. The line is the whole
// message, its send command (with the running turn's owner and head) and its
// place in the arrival order, so a restart after the cancel puts it back ready
// to send; SubmitInbox keeps that place and writes no second line. Otherwise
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
	owner := target.Accepted.StandingAgentID
	if owner == "" {
		s.log.Info("conversation.inbox.interrupt_not_released_early", "module", "conversation",
			"conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "target_operation_id", cmd.InterruptOperationID,
			"cause", "running_turn_owner_unknown", "effect", "the turn is interrupted by the normal Send-now path after the conversation checks")
		return false, nil
	}
	// The running turn pins its conversation in the parse cache
	// (liveTranscriptPins), so the identities retained from earlier hosts are
	// read from memory, without the transcript lock the turn may be holding.
	state := files.openState(string(cmd.ConversationID))
	if state == nil {
		s.log.Info("conversation.inbox.interrupt_not_released_early", "module", "conversation",
			"conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "target_operation_id", cmd.InterruptOperationID,
			"cause", "running_turn_transcript_not_parsed", "effect", "the turn is interrupted by the normal Send-now path after the conversation checks")
		return false, nil
	}
	if err := state.checkLoadedInboxIdentity(cmd.ItemID); err != nil {
		return false, err
	}
	f := s.flight()
	f.mu.Lock()
	if f.appending == nil {
		f.appending = make(map[seam.OpaqueID]seam.InboxItem)
	}
	f.appending[cmd.ItemID] = pending.item
	sequence := f.nextInboxSequence()
	f.mu.Unlock()
	if err := s.checkExactInboxTarget(ctx, cmd); err != nil {
		return false, err
	}
	coord := seam.ConversationCoordinate{ConversationID: cmd.ConversationID, StandingAgentID: owner,
		HeadID: seam.OpaqueID(target.ExpectedHeadID), Generation: int(target.ExpectedGeneration)}
	item := submittedInboxItem(*cmd, coord, sequence, time.Now().UTC())
	f.mu.Lock()
	pending.item = item
	f.appending[cmd.ItemID] = item
	f.mu.Unlock()
	if err := s.writeInboxQueueLine(item, submissionReplay(pending), "send_now_exact"); err != nil {
		return false, err
	}
	pending.queued = true
	onQueued := cmd.OnQueued
	cmd.OnQueued = nil
	onQueued()
	s.log.Info("conversation.inbox.interrupt_released_after_queue_line", "module", "conversation",
		"conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "target_operation_id", cmd.InterruptOperationID,
		"cause", "queue_line_saved_and_target_turn_running", "effect", "the running turn is cancelled before the message is stored in the inbox")
	return true, nil
}

func (s *Store) releaseInterruptSubmission(pending *inboxSubmissionAttempt, remember bool) {
	defer announceQuietChange()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	id := pending.item.ItemID
	delete(f.appending, id)
	if pending.queued && f.inbox[id] == nil {
		// Its line was written before the turn was cancelled, but the message
		// was not queued after all: a restart must not bring it back. The
		// settle line is written while the reservation still holds the id, so
		// a same-ID retry (refused as still being queued until then) cannot
		// queue a line first that this settle would close.
		f.mu.Unlock()
		s.settleInboxQueued([]seam.InboxItem{pending.item}, "not_queued")
		f.mu.Lock()
	}
	delete(f.inboxSubmissions, id)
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
