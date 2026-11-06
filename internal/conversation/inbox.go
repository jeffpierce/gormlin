package conversation

import (
	"context"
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

func (s *Store) SubmitInbox(ctx context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	if cmd.ItemID == "" || !inboxHasContent(cmd.Content) {
		return seam.InboxItem{}, admissionProtocol("inbox_empty", "Add a message or attachment before sending.")
	}
	if cmd.Mode != "accumulate" && cmd.Mode != "interrupt" {
		return seam.InboxItem{}, admissionProtocol("inbox_mode", "Unknown inbox delivery mode.")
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
		return old.item, nil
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
	if err = appendInboxQueued(item.ConversationID, item); err != nil {
		s.log.Error("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "cause", err.Error())
		return seam.InboxItem{}, err
	}
	f.inbox[cmd.ItemID] = &inboxRecord{item: item, principal: cmd.Endpoint.PrincipalID, durable: true}
	notifyInbox(item.ConversationID)
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "origin", "operator", "state", "pending", "mode", cmd.Mode, "arrival_sequence", sequence)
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
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.inbox[cmd.ItemID]
	if !ok || r.item.ConversationID != cmd.ConversationID {
		return seam.InboxItem{}, admissionProtocol("inbox_missing", "This message is no longer queued.")
	}
	item := r.item
	if item.State != "pending" && !(remove && item.State == "failed") {
		return item, admissionConflict("inbox_already_prepared", "This message has entered delivery; its saved content is unchanged.")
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
	if r.durable {
		var durableErr error
		if remove {
			durableErr = appendInboxSettled(item.ConversationID, item.ItemID, "removed")
		} else {
			durableErr = appendInboxQueued(item.ConversationID, item)
		}
		if durableErr != nil {
			s.log.Error("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "cause", durableErr.Error())
			return r.item, durableErr
		}
	}
	r.item = item
	notifyInbox(item.ConversationID)
	s.finishInboxControl(item)
	s.log.Info("conversation.inbox.changed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "state", item.State, "revision", item.Revision)
	return item, nil
}
