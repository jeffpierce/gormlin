package conversation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SubmitDiscordInbox admits one host-verified Discord event into the normal
// operator inbox. A redelivery of the same event remains bound to its original
// conversation after tab changes.
func (s *Store) SubmitDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	if err := validateDiscordAdmission(admission); err != nil {
		return out, err
	}
	st := discordState
	sourceKey := [2]string{string(admission.Source.IntegrationID), admission.Source.EventID}
	st.mu.Lock()
	old, seen := st.sources[sourceKey]
	st.mu.Unlock()
	if seen {
		receipt, dupErr := s.readDiscordDuplicate(ctx, admission.Endpoint, old)
		if !errors.Is(dupErr, errDiscordItemLost) {
			return receipt, dupErr
		}
		// The earlier process admitted this event but exited before the
		// message was committed, so nothing of it remains. The redelivery is
		// the only copy; it is admitted as a new item.
		s.log.Info("conversation.discord.event_readmitted", "module", "conversation", "event_id", admission.Source.EventID,
			"integration_id", admission.Source.IntegrationID, "lost_item_id", old.item, "conversation_id", old.conversation)
		st.mu.Lock()
		delete(st.sources, sourceKey)
		st.mu.Unlock()
	}
	target, err := discordTarget(ctx, admission)
	if err != nil {
		s.log.Warn("conversation.discord.route_refused", "effect", "the Discord event is not delivered to a conversation", "module", "conversation", "event_id", admission.Source.EventID,
			"routed_by", discordRouteReason(admission.Source.RouteIntent), "cause", err.Error())
		return out, err
	}
	attachment, err := openAttachment(ctx, admission.Endpoint, target.ConversationID)
	if err != nil {
		return out, err
	}
	if admission.Source.RouteIntent != nil && admission.Source.RouteIntent.RemoteThreadID != "" {
		if err = bindDiscordThread(admission.Source, target, attachment); err != nil {
			return out, err
		}
	}
	coord := seam.AttachmentCoordinate{Endpoint: admission.Endpoint, AttachmentID: attachment.AttachmentID,
		AttachmentRevision: attachment.Revision, ConversationID: target.ConversationID}
	now := time.Now().UTC()
	itemID := seam.NewOpaqueID()
	command := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
		CommandID: itemID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: int(target.Generation),
		MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Input: admission.Content, Stream: true, Origin: &seam.AcceptedOrigin{AttachmentCoordinate: coord, Kind: "local-gui", Transport: "discord"}}
	// The event is recorded in the conversation's transcript before its item
	// is queued, so a failed write queues nothing.
	if err = appendDiscordEventAdmitted(target.ConversationID, admission.Source, itemID); err != nil {
		return out, err
	}
	f := s.flight()
	f.mu.Lock()
	sequence := f.nextInboxSequence()
	item := seam.InboxItem{ItemID: itemID, ConversationID: target.ConversationID, Origin: "operator", Transport: "discord",
		SourceRef: "Discord DM", Content: admission.Content, State: "pending", Revision: 1,
		ArrivalSequence: sequence, CreatedAt: now, Send: &command}
	// The item's own copy follows the admission line; a crash between the two
	// leaves the event admitted with nothing queued, and Discord's redelivery
	// of that event is admitted anew (errDiscordItemLost above).
	if err = appendInboxQueued(target.ConversationID, item); err != nil {
		f.mu.Unlock()
		s.log.Error("conversation.inbox.durable_write_failed", "module", "conversation", "conversation_id", target.ConversationID, "item_id", itemID, "cause", err.Error())
		return out, err
	}
	f.inbox[itemID] = &inboxRecord{item: item, durable: true}
	f.mu.Unlock()
	notifyInbox(target.ConversationID)
	st.mu.Lock()
	st.sources[sourceKey] = discordSource{bot: admission.Source.BotID, operator: admission.Source.OperatorID,
		channel: admission.Source.DMChannelID, item: itemID, conversation: target.ConversationID}
	st.mu.Unlock()
	s.log.Info("conversation.discord.inbox_admitted", "module", "conversation", "item_id", itemID, "conversation_id", target.ConversationID,
		"integration_id", admission.Source.IntegrationID, "arrival_sequence", sequence,
		"routed_by", discordRouteReason(admission.Source.RouteIntent), "event_id", admission.Source.EventID)
	return seam.DiscordInboxReceipt{Conversation: target, Attachment: attachment, Item: item}, nil
}

func validateDiscordAdmission(a seam.DiscordInboxAdmission) error {
	s := a.Source
	if s.IntegrationID == "" || s.EventID == "" || s.BotID == "" || s.OperatorID == "" || s.DMChannelID == "" ||
		s.BindingRev < 1 || s.ConfigRev < 1 || len(s.EventID) > 128 || !inboxHasContent(a.Content) {
		return admissionProtocol("discord_event_invalid", "The Discord event is missing required host-verified identity or content.")
	}
	if len(a.Content.Blocks) > 64 {
		return admissionProtocol("discord_content_limit", "This Discord message has too many content blocks.")
	}
	return nil
}

// discordTarget resolves where an inbound event belongs: Main, or the
// conversation a replied-to message or mapped thread names.
func discordTarget(ctx context.Context, a seam.DiscordInboxAdmission) (seam.ConversationCoordinate, error) {
	intent := a.Source.RouteIntent
	if intent == nil || (intent.RemoteMessageID == "" && intent.RemoteThreadID == "") {
		main, err := readStandingRoute(ctx)
		return main.Target, err
	}
	if err := registerLoadedDiscordRoutes(); err != nil {
		return seam.ConversationCoordinate{}, err
	}
	st := discordState
	st.mu.Lock()
	thread, haveThread := st.threads[discordRouteKey{string(a.Source.IntegrationID), a.Source.BotID, a.Source.DMChannelID, intent.RemoteThreadID}]
	message, haveMessage := st.messages[discordRouteKey{string(a.Source.IntegrationID), a.Source.BotID, a.Source.DMChannelID, intent.RemoteMessageID}]
	st.mu.Unlock()
	if intent.RemoteThreadID != "" && haveThread {
		return readCoordinate(ctx, thread.conversation)
	}
	if intent.RemoteMessageID == "" {
		if intent.RemoteThreadID != "" {
			return seam.ConversationCoordinate{}, admissionProtocol("discord_route_unknown", "The Discord thread is not mapped to a saved Gormlin conversation.")
		}
		return seam.ConversationCoordinate{}, admissionProtocol("discord_route_unsupported", "This Discord reply does not identify a supported prior conversation message.")
	}
	if !haveMessage {
		return seam.ConversationCoordinate{}, admissionProtocol("discord_route_unknown", "The referenced Discord message is not mapped to a saved Gormlin conversation.")
	}
	return readCoordinate(ctx, message.conversation)
}

// bindDiscordThread maps the event's thread to its conversation, recording the
// binding in the conversation's transcript first. A mapped thread is left as is.
func bindDiscordThread(source seam.DiscordSourceEvent, target seam.ConversationCoordinate, attachment seam.ConversationAttachment) error {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	key := discordRouteKey{string(source.IntegrationID), source.BotID, source.DMChannelID, source.RouteIntent.RemoteThreadID}
	if _, ok := st.threads[key]; ok {
		return nil
	}
	if err := appendDiscordThreadBound(target.ConversationID, source, attachment.AttachmentID); err != nil {
		return err
	}
	st.threads[key] = discordRoute{conversation: target.ConversationID, attachment: attachment.AttachmentID}
	return nil
}

// errDiscordItemLost marks a rebuilt event whose inbox item is nowhere: not in
// the inbox and not in a committed message of the conversation.
var errDiscordItemLost = errors.New("conversation: Discord source mapping points at an inbox item that no longer exists")

func (s *Store) readDiscordDuplicate(ctx context.Context, endpoint seam.SurfaceEndpoint, source discordSource) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	target, err := readCoordinate(ctx, source.conversation)
	if err != nil {
		return out, err
	}
	attachment, err := openAttachment(ctx, endpoint, target.ConversationID)
	if err != nil {
		return out, err
	}
	item, ok := s.ReadInboxItem(source.item)
	if !ok && source.rebuilt && s.transcriptFiles != nil {
		// The item was committed by an earlier process; its message keeps it.
		var lookupErr error
		if item, ok, lookupErr = s.transcriptFiles.committedInboxItem(ctx, string(source.conversation), source.item); lookupErr != nil {
			return out, lookupErr
		}
	}
	if !ok && source.rebuilt {
		return out, errDiscordItemLost
	}
	if !ok {
		return out, fmt.Errorf("conversation: Discord source mapping points at an inbox item that is gone")
	}
	return seam.DiscordInboxReceipt{Item: item, Conversation: target, Attachment: attachment, Duplicate: true}, nil
}
