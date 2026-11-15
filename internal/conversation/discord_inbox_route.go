package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	return bindDiscordThreadContext(context.Background(), source, target, attachment)
}

func bindDiscordThreadContext(ctx context.Context, source seam.DiscordSourceEvent, target seam.ConversationCoordinate, attachment seam.ConversationAttachment) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	key := discordRouteKey{string(source.IntegrationID), source.BotID, source.DMChannelID, source.RouteIntent.RemoteThreadID}
	if _, ok := st.threads[key]; ok {
		return nil
	}
	if err := appendDiscordThreadBoundContext(ctx, target.ConversationID, source, attachment.AttachmentID); err != nil {
		return err
	}
	st.threads[key] = discordRoute{conversation: target.ConversationID, attachment: attachment.AttachmentID}
	return nil
}
