package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	payloadDigest, routeDigest, err := discordDigests(admission.Content, admission.Source.RouteIntent)
	if err != nil {
		return out, err
	}
	if err = requireEndpointTx(ctx, admission.Endpoint); err != nil {
		return out, err
	}
	st := discordState
	sourceKey := [2]string{string(admission.Source.IntegrationID), admission.Source.EventID}
	st.mu.Lock()
	old, seen := st.sources[sourceKey]
	st.mu.Unlock()
	if seen {
		if old.principal != admission.Endpoint.PrincipalID || old.bot != admission.Source.BotID || old.operator != admission.Source.OperatorID ||
			old.channel != admission.Source.DMChannelID || old.payloadDigest != payloadDigest || old.routeDigest != routeDigest {
			return out, catalogError(seam.CodeConversationActionConflict, "discord_event_reused", "This Discord event identity was already used with different content or routing.")
		}
		return s.readDiscordDuplicate(ctx, admission.Endpoint, old.item, old.conversation)
	}
	target, err := discordTarget(ctx, admission)
	if err != nil {
		return out, err
	}
	attachment, err := openAttachmentTx(ctx, admission.Endpoint, target.ConversationID)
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
	f := s.flight()
	f.mu.Lock()
	sequence := f.nextInboxSequence()
	item := seam.InboxItem{ItemID: itemID, ConversationID: target.ConversationID, Origin: "operator", Transport: "discord",
		SourceRef: "Discord DM", Content: admission.Content, State: "pending", Revision: 1,
		ArrivalSequence: sequence, CreatedAt: now, Send: &command}
	f.inbox[itemID] = &inboxRecord{item: item, principal: admission.Endpoint.PrincipalID}
	f.mu.Unlock()
	st.mu.Lock()
	st.sources[sourceKey] = discordSource{principal: admission.Endpoint.PrincipalID, bot: admission.Source.BotID, operator: admission.Source.OperatorID,
		channel: admission.Source.DMChannelID, payloadDigest: payloadDigest, routeDigest: routeDigest, item: itemID, conversation: target.ConversationID}
	st.mu.Unlock()
	s.log.Info("conversation.discord.inbox_admitted", "module", "conversation", "item_id", itemID, "conversation_id", target.ConversationID,
		"integration_id", admission.Source.IntegrationID, "arrival_sequence", sequence)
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

func discordDigests(content seam.Content, intent *seam.DiscordRouteIntent) (string, string, error) {
	contentJSON, err := json.Marshal(content)
	if err != nil {
		return "", "", err
	}
	routeJSON, err := json.Marshal(intent)
	if err != nil {
		return "", "", err
	}
	return digestDiscord(contentJSON), digestDiscord(routeJSON), nil
}

func digestDiscord(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

// discordTarget resolves where an inbound event belongs: Main, or the
// conversation a replied-to message or mapped thread names.
func discordTarget(ctx context.Context, a seam.DiscordInboxAdmission) (seam.ConversationCoordinate, error) {
	intent := a.Source.RouteIntent
	if intent == nil || (intent.RemoteMessageID == "" && intent.RemoteThreadID == "") {
		main, err := routeTx(ctx)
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
		if intent.RemoteMessageID != "" && (!haveMessage || message.conversation != thread.conversation) {
			return seam.ConversationCoordinate{}, admissionProtocol("discord_route_mismatch", "The Discord thread and reply do not map to the same saved conversation.")
		}
		return coordinateTx(ctx, thread.conversation)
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
	return coordinateTx(ctx, message.conversation)
}

func bindDiscordThread(source seam.DiscordSourceEvent, target seam.ConversationCoordinate, attachment seam.ConversationAttachment) error {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	key := discordRouteKey{string(source.IntegrationID), source.BotID, source.DMChannelID, source.RouteIntent.RemoteThreadID}
	if old, ok := st.threads[key]; ok {
		if old.conversation != target.ConversationID || old.attachment != attachment.AttachmentID {
			return catalogError(seam.CodeConversationActionConflict, "discord_thread_reused", "This Discord thread identity is already mapped to another saved conversation.")
		}
		return nil
	}
	st.threads[key] = discordRoute{conversation: target.ConversationID, attachment: attachment.AttachmentID}
	return nil
}

func (s *Store) readDiscordDuplicate(ctx context.Context, endpoint seam.SurfaceEndpoint, itemID, conversationID seam.OpaqueID) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	target, err := coordinateTx(ctx, conversationID)
	if err != nil {
		return out, err
	}
	attachment, err := openAttachmentTx(ctx, endpoint, target.ConversationID)
	if err != nil {
		return out, err
	}
	item, ok := s.ReadInboxItem(itemID)
	if !ok {
		return out, fmt.Errorf("conversation: Discord source mapping points at an inbox item that is gone")
	}
	if item.ConversationID != target.ConversationID || item.Transport != "discord" {
		return out, fmt.Errorf("conversation: Discord source mapping points at a mismatched inbox item")
	}
	return seam.DiscordInboxReceipt{Item: item, Conversation: target, Attachment: attachment, Duplicate: true}, nil
}
