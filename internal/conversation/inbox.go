package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func inboxHasContent(content seam.Content) bool {
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockImage || block.Type == seam.ContentBlockDocument || (block.Type == seam.ContentBlockText && strings.TrimSpace(block.Text) != "") {
			return true
		}
	}
	return false
}

// The attachment can be refreshed and the captured interrupt target is kept
// from the first attempt. Effect-bearing input and payer/route selection may
// not change when an item identity is retried.
func inboxRequestIdentity(cmd seam.InboxSubmit) ([]byte, error) {
	if cmd.ExactTarget {
		// A replay uses the original selection even if the running turn changed.
		cmd.FallbackBinding = nil
	}
	return json.Marshal(struct {
		Principal       seam.OpaqueID           `json:"principal"`
		Mode            string                  `json:"mode"`
		Content         seam.Content            `json:"content"`
		RouteModel      *seam.RouteModelIntent  `json:"route_model"`
		FallbackBinding *seam.BindingCoordinate `json:"fallback_binding"`
	}{cmd.Endpoint.PrincipalID, cmd.Mode, cmd.Content, cmd.RouteModel, cmd.FallbackBinding})
}

func (s *Store) SubmitInbox(ctx context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if cmd.ItemID == "" || !inboxHasContent(cmd.Content) {
		return seam.InboxItem{}, admissionProtocol("inbox_empty", "Add a message or attachment before sending.")
	}
	if cmd.Mode != "accumulate" && cmd.Mode != "interrupt" {
		return seam.InboxItem{}, admissionProtocol("inbox_mode", "Unknown inbox delivery mode.")
	}
	identity, err := inboxRequestIdentity(cmd)
	if err != nil {
		return seam.InboxItem{}, err
	}
	f := s.flight()
	var reserved *inboxSubmissionAttempt
	if cmd.ExactTarget && cmd.Mode == "interrupt" {
		if err := s.checkExactInboxTarget(ctx, &cmd); err != nil {
			return seam.InboxItem{}, err
		}
		var remember bool
		reserved, remember, err = s.reserveInterruptSubmission(ctx, &cmd, identity)
		if err != nil {
			s.log.Info("conversation.inbox.interrupt_reservation_refused", "module", "conversation", "conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "cause", err.Error())
			return seam.InboxItem{}, err
		}
		if reserved != nil {
			defer func() { s.releaseInterruptSubmission(reserved, remember) }()
			signalled, signalErr := s.signalReservedInterrupt(ctx, &cmd, reserved)
			if signalErr != nil {
				return seam.InboxItem{}, signalErr
			}
			remember = remember || signalled
		}
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(cmd.ConversationID))
	if err != nil {
		return seam.InboxItem{}, err
	}
	defer lease.Release()
	if rolloverSettlementPending(cmd.ConversationID) {
		return seam.InboxItem{}, inboxRehomePending()
	}
	rollover, err := s.ReadContextSuccessor(ctx, cmd.ConversationID)
	if err != nil {
		return seam.InboxItem{}, err
	}
	if rollover.Phase == "committed" {
		if cmd.ExactTarget {
			return seam.InboxItem{}, admissionConflict("inbox_context_ended", "This conversation has ended. Open the new conversation to send your message.")
		}
		if rollover.Predecessor.ConversationID != cmd.ConversationID || rollover.Successor == nil || rollover.Successor.ConversationID == "" || rollover.Successor.ConversationID == cmd.ConversationID {
			return seam.InboxItem{}, admissionConflict("inbox_successor_unavailable", "This conversation's saved successor cannot be verified. Review the conversation before retrying.")
		}
		return seam.InboxItem{}, seam.ErrInboxSuccessorChanged
	}
	// The conversation is the admission authority. A moving head,
	// active operation, or attached UI revision does not invalidate a correction.
	coord, err := readCoordinate(ctx, cmd.ConversationID)
	if err != nil {
		return seam.InboxItem{}, err
	}
	if cmd.ExactTarget {
		if err := s.checkExactInboxTarget(ctx, &cmd); err != nil {
			return seam.InboxItem{}, err
		}
	}
	var retainedErr error
	if cmd.ExactTarget {
		retainedErr = s.checkRetainedInboxIdentity(cmd.ConversationID, cmd.ItemID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if old, ok := f.inbox[cmd.ItemID]; ok {
		if old.rehome != nil {
			return seam.InboxItem{}, inboxRehomeStatus(old.rehome)
		}
		// A restored inbox line carries no principal or submission mode. It is
		// evidence for operator review, not authority to replay this submission.
		if len(old.requestIdentity) == 0 || old.item.ConversationID != cmd.ConversationID || !bytes.Equal(old.requestIdentity, identity) {
			return seam.InboxItem{}, admissionConflict("inbox_item_identity_conflict", "This message identity already has different or unverified retained work. Review the saved message before sending again.")
		}
		return old.item, nil
	}
	if pending := f.inboxSubmissions[cmd.ItemID]; pending != nil && pending != reserved {
		if pending.interrupt != nil || pending.item.ConversationID != cmd.ConversationID || !bytes.Equal(pending.requestIdentity, identity) {
			return seam.InboxItem{}, admissionConflict("inbox_item_identity_conflict", "This message identity already has different or unverified retained work. Review the saved message before sending again.")
		}
		return s.finishInboxSubmission(ctx, f, pending)
	}
	if retainedErr != nil {
		return seam.InboxItem{}, retainedErr
	}
	if reserved == nil && ((cmd.ExactTarget && cmd.Mode == "interrupt") || inboxIdentityTakenLocked(f, cmd.ItemID)) {
		return seam.InboxItem{}, inboxIdentityConflict()
	}
	sequence := f.nextInboxSequence()
	now := time.Now().UTC()
	command := seam.SendCommand{CommandID: cmd.ItemID, StandingAgentID: coord.StandingAgentID,
		ConversationID: coord.ConversationID, ConversationHeadID: coord.HeadID, ExpectedConversationGeneration: int(coord.Generation),
		MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration, Input: cmd.Content,
		RouteModel: cmd.RouteModel, Stream: true, Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: cmd.AttachmentCoordinate}}
	command.SchemaVersion = seam.SchemaSendCommand
	if cmd.FallbackBinding != nil {
		command.ModelBindingID = cmd.FallbackBinding.ModelBindingID
		command.ExecutionMode = cmd.FallbackBinding.ExecutionMode
	}
	if command.RouteModel == nil {
		command.RouteModel = cmd.FallbackRouteModel
	}
	if command.RouteModel != nil {
		command.ExecutionMode = command.RouteModel.ExecutionMode
		command.ModelBindingID = ""
	}
	item := seam.InboxItem{ItemID: cmd.ItemID, ConversationID: cmd.ConversationID, Origin: "operator", InterruptOperationID: cmd.InterruptOperationID,
		Content: cmd.Content, State: "pending", Revision: 1, ArrivalSequence: sequence, CreatedAt: now, Send: &command}
	pending := &inboxSubmissionAttempt{item: item, principal: cmd.Endpoint.PrincipalID, mode: cmd.Mode, requestIdentity: identity}
	if f.inboxSubmissions == nil {
		f.inboxSubmissions = make(map[seam.OpaqueID]*inboxSubmissionAttempt)
	}
	if cmd.Mode == "interrupt" {
		// Send now: the running turn is cancelled (cmd.OnQueued) before the queue
		// line is written, and the write does not hold flight.mu.
		if reserved == nil {
			f.inboxSubmissions[cmd.ItemID] = pending
			defer delete(f.inboxSubmissions, cmd.ItemID)
		}
		return s.finishInterruptSubmission(ctx, f, pending, cmd.OnQueued)
	}
	f.inboxSubmissions[cmd.ItemID] = pending
	return s.finishInboxSubmission(ctx, f, pending)
}

// finishInboxSubmission is called under flight.mu. The message is queued from
// this process's memory; the saved copy is a review record. A write that
// fails does not hold the message back: it is queued, with one WARN.
func (s *Store) finishInboxSubmission(ctx context.Context, f *flightMemory, pending *inboxSubmissionAttempt) (seam.InboxItem, error) {
	item := pending.item
	durable := s.writeInboxQueueLine(ctx, item, "queue")
	delete(f.inboxSubmissions, item.ItemID)
	f.inbox[item.ItemID] = &inboxRecord{item: item, principal: pending.principal, mode: pending.mode, requestIdentity: pending.requestIdentity, durable: durable}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "origin", "operator", "state", "pending", "mode", pending.mode, "arrival_sequence", item.ArrivalSequence)
	return item, nil
}

func (s *Store) ListInbox(ctx context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []*inboxRecord{}
	for _, r := range f.inbox {
		if r.item.ConversationID == coord.ConversationID {
			rows = append(rows, r)
		}
	}
	sortByArrival(rows)
	return itemsOf(rows), nil
}

func (s *Store) EditInbox(ctx context.Context, cmd seam.InboxMutation, remove bool) (seam.InboxItem, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.inbox[cmd.ItemID]
	if !ok || r.item.ConversationID != cmd.ConversationID {
		return seam.InboxItem{}, admissionProtocol("inbox_missing", "This message is no longer queued.")
	}
	// The person's own message can always be removed or edited. A claim that
	// failed is released here; one still being written is left to notice the
	// change and give the item up (inbox_claim_attempt.go validates it).
	if r.claim != nil && inboxClaimStuck(r.claim) {
		s.releaseStuckInboxClaimLocked(ctx, f, r.claim)
	}
	item := r.item
	if r.rehome != nil {
		return item, inboxRehomeStatus(r.rehome)
	}
	if item.State != "pending" && !(remove && item.State == "failed") {
		if remove {
			return item, admissionConflict("inbox_already_prepared", "This message was already handed to the model, so it cannot be taken back. It stays as sent.")
		}
		return item, admissionConflict("inbox_already_prepared", "This message was already handed to the model, so it cannot be changed. It stays as sent.")
	}
	if r.claim != nil {
		s.log.Info("conversation.inbox.changed_during_claim", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
			"claim_id", r.claim.id, "remove", remove, "effect", "the claim in progress gives this item up")
	}
	if cmd.ExpectedRevision != item.Revision {
		if !remove {
			return item, admissionConflict("inbox_item_changed", "This message changed while you were editing it. Your draft is retained; review the current message before saving again.")
		}
		// Removing does not depend on the revision the person last saw.
		if cmd.ExpectedRevision != 0 {
			s.log.Info("conversation.inbox.remove_revision_ignored", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
				"given_revision", cmd.ExpectedRevision, "current_revision", item.Revision)
		}
	}
	state := seam.InboxStatePending
	if remove {
		state = seam.InboxStateRemoved
	} else {
		if !inboxHasContent(cmd.Content) {
			return item, admissionProtocol("inbox_empty", "A pending message needs text or an image.")
		}
		item.Content = cmd.Content
		item.EditedBy = cmd.Endpoint.PrincipalID
		// The operator's text replaces the published child result; the card
		// would describe content the parent no longer receives.
		dropped := item.ChildResult != nil
		item.ChildResult = nil
		if dropped {
			s.log.Info("conversation.inbox.child_result_marker_dropped", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "cause", "operator_edit")
		}
		if item.Send != nil {
			send := *item.Send
			send.Input = cmd.Content
			item.Send = &send
		}
	}
	item.State, item.Revision = state, item.Revision+1
	if err := s.supersedeGoalWake(ctx, r.item); err != nil {
		return r.item, err
	}
	if err := s.supersedeJobWake(ctx, r.item); err != nil {
		return r.item, err
	}
	if r.durable {
		var durableErr error
		files, filesErr := settledFiles(s.transcriptFiles)
		if filesErr != nil {
			durableErr = filesErr
		} else if remove {
			durableErr = appendInboxSettledContext(ctx, files, item.ConversationID, item.ItemID, "removed")
		} else {
			durableErr = appendInboxQueuedContext(ctx, files, item)
		}
		if durableErr != nil {
			// The change is the person's and is made in memory; the saved copy is a
			// review record, and a restart settles a stale one (inbox_durable_restore.go).
			s.log.Warn("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
				"remove", remove, "cause", durableErr.Error(), "effect", "the change is made; the saved copy of the message still shows the old text")
		}
	}
	r.item = item
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	s.finishInboxControl(item, nil)
	s.log.Info("conversation.inbox.changed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "state", item.State, "revision", item.Revision)
	return item, nil
}
