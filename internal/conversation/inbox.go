package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if old, ok := f.inbox[cmd.ItemID]; ok {
		if old.claim != nil {
			return seam.InboxItem{}, inboxClaimStatus(old.claim)
		}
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
	if pending := f.inboxSubmissions[cmd.ItemID]; pending != nil {
		if pending.item.ConversationID != cmd.ConversationID || !bytes.Equal(pending.requestIdentity, identity) {
			return seam.InboxItem{}, admissionConflict("inbox_item_identity_conflict", "This message identity already has different or unverified retained work. Review the saved message before sending again.")
		}
		return s.finishInboxSubmission(ctx, f, pending)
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
	if cmd.RouteModel != nil {
		command.ExecutionMode = cmd.RouteModel.ExecutionMode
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
		return s.finishInterruptSubmission(ctx, f, pending, cmd.OnQueued)
	}
	f.inboxSubmissions[cmd.ItemID] = pending
	return s.finishInboxSubmission(ctx, f, pending)
}

// finishInboxSubmission is called under flight.mu. It keeps the original
// command and attempted line across an uncertain append in this process.
func (s *Store) finishInboxSubmission(ctx context.Context, f *flightMemory, pending *inboxSubmissionAttempt) (seam.InboxItem, error) {
	item := pending.item
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return seam.InboxItem{}, err
	}
	value := inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item, Send: item.Send}
	committed := false
	if pending.cause != nil {
		committed, err = reconcileTranscriptFact(context.WithoutCancel(ctx), string(item.ConversationID), factInboxQueue, value, pending.cause, files)
		if err != nil {
			return seam.InboxItem{}, errors.Join(pending.cause, err)
		}
		if committed {
			notifyActivityContext(ctx, string(item.ConversationID))
		}
	}
	if !committed {
		err = appendInboxQueuedContext(ctx, files, item)
		if err != nil {
			var attempted *TranscriptAppendError
			if errors.As(err, &attempted) {
				pending.cause = err
			} else {
				delete(f.inboxSubmissions, item.ItemID)
			}
			s.log.Error("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "cause", err.Error())
			return seam.InboxItem{}, err
		}
	}
	delete(f.inboxSubmissions, item.ItemID)
	f.inbox[item.ItemID] = &inboxRecord{item: item, principal: pending.principal, mode: pending.mode, requestIdentity: pending.requestIdentity, durable: true}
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
	item := r.item
	if r.claim != nil {
		return item, inboxClaimStatus(r.claim)
	}
	if r.rehome != nil {
		return item, inboxRehomeStatus(r.rehome)
	}
	if item.State != "pending" && !(remove && item.State == "failed") {
		return item, admissionConflict("inbox_already_prepared", "This message has entered delivery; its saved content is unchanged.")
	}
	if cmd.ExpectedRevision != item.Revision {
		return item, admissionConflict("inbox_item_changed", "This message changed while you were editing it. Your draft is retained; review the current message before saving again.")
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
			s.log.Error("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "cause", durableErr.Error())
			return r.item, durableErr
		}
	}
	r.item = item
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	s.finishInboxControl(item, nil)
	s.log.Info("conversation.inbox.changed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "state", item.State, "revision", item.Revision)
	return item, nil
}
