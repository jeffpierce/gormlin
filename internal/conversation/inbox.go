package conversation

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func inboxHasContent(content seam.Content) bool {
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockImage || (block.Type == seam.ContentBlockText && strings.TrimSpace(block.Text) != "") {
			return true
		}
	}
	return false
}

func (s *Store) SubmitInbox(ctx context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	if cmd.ItemID == "" || !inboxHasContent(cmd.Content) {
		return seam.InboxItem{}, admissionProtocol("inbox_empty", "Add a message or image before sending.")
	}
	if cmd.Mode != "accumulate" && cmd.Mode != "interrupt" {
		return seam.InboxItem{}, admissionProtocol("inbox_mode", "Unknown inbox delivery mode.")
	}
	// The principal and conversation are the admission authority. A moving head,
	// active operation, or attached UI revision does not invalidate a correction.
	if err := requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return seam.InboxItem{}, err
	}
	coord, err := coordinateTx(ctx, nil, cmd.ConversationID)
	if err != nil {
		return seam.InboxItem{}, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if old, ok := f.inbox[cmd.ItemID]; ok {
		if old.item.ConversationID != cmd.ConversationID || old.principal != cmd.Endpoint.PrincipalID {
			return old.item, admissionConflict("inbox_identity_reused", "This message identity belongs to another conversation.")
		}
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
	f.inbox[cmd.ItemID] = &inboxRecord{item: item, principal: cmd.Endpoint.PrincipalID}
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "origin", "operator", "state", "pending", "mode", cmd.Mode, "arrival_sequence", sequence)
	return item, nil
}

func (s *Store) ListInbox(ctx context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	if err := requireEndpointTx(ctx, nil, coord.Endpoint); err != nil {
		return nil, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []*inboxRecord{}
	for _, r := range f.inbox {
		if r.item.ConversationID == coord.ConversationID && r.principal == coord.Endpoint.PrincipalID {
			rows = append(rows, r)
		}
	}
	sortByArrival(rows)
	return itemsOf(rows), nil
}

func (s *Store) EditInbox(ctx context.Context, cmd seam.InboxMutation, remove bool) (seam.InboxItem, error) {
	if err := requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return seam.InboxItem{}, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.inbox[cmd.ItemID]
	if !ok || r.item.ConversationID != cmd.ConversationID || r.principal != cmd.Endpoint.PrincipalID {
		return seam.InboxItem{}, admissionProtocol("inbox_missing", "This message is no longer queued.")
	}
	item := r.item
	if item.State != "pending" && !(remove && item.State == "failed") {
		return item, admissionConflict("inbox_already_prepared", "This message has entered delivery; its saved content is unchanged.")
	}
	if cmd.ExpectedRevision != item.Revision {
		return item, admissionConflict("inbox_edit_revision", "The pending message changed; refresh it before editing.")
	}
	state := "pending"
	if remove {
		state = "removed"
	} else {
		if !inboxHasContent(cmd.Content) {
			return item, admissionProtocol("inbox_empty", "A pending message needs text or an image.")
		}
		item.Content = cmd.Content
		item.EditedBy = cmd.Endpoint.PrincipalID
		if item.Send != nil {
			send := *item.Send
			send.Input = cmd.Content
			item.Send = &send
		}
	}
	item.State, item.Revision = state, item.Revision+1
	r.item = item
	s.finishInboxControl(item)
	s.log.Info("conversation.inbox.changed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "state", item.State, "revision", item.Revision)
	return item, nil
}
