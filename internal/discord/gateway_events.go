package discord

import (
	"fmt"
	"log/slog"

	"github.com/bwmarrin/discordgo"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// verifyOperatorDM asks Discord for the DM channel between the bot and the
// bound operator and requires it to be the configured channel. It is the single
// proof that inbound messages and replies use the operator's DM: the gateway
// does not cache DM channels for bots, so the cache cannot be consulted.
func verifyOperatorDM(session *discordgo.Session, d seam.DiscordDestination) error {
	channel, err := session.UserChannelCreate(d.OperatorID)
	if err != nil {
		slog.Warn("discord DM channel lookup failed", "module", "discord", "effect", "the Discord connection is refused until a DM can be opened", "operator_id", d.OperatorID, "cause", err.Error())
		return fmt.Errorf("Discord could not open a DM with user %s (the bot must share a server with that user, who must allow DMs from server members): %w", d.OperatorID, err)
	}
	if channel.ID != d.DMChannelID {
		slog.Warn("discord DM channel mismatch", "module", "discord", "effect", "the Discord connection is refused until the DM channel id is corrected", "operator_id", d.OperatorID,
			"configured_channel_id", d.DMChannelID, "actual_channel_id", channel.ID)
		return fmt.Errorf("the configured DM channel ID %s is not the bot's DM with user %s; Discord says that channel ID is %s",
			d.DMChannelID, d.OperatorID, channel.ID)
	}
	slog.Debug("discord DM channel verified", "module", "discord", "operator_id", d.OperatorID, "channel_id", channel.ID)
	return nil
}

func routeMessageID(intent *seam.DiscordRouteIntent) string {
	if intent == nil {
		return ""
	}
	return intent.RemoteMessageID
}

// addLinkLogging records gateway connection transitions so a stuck connection
// shows where it stopped. It returns the function that removes the handlers.
func (g *Gateway) addLinkLogging() func() {
	id := g.config.Destination.IntegrationID
	removers := []func(){
		g.session.AddHandler(func(*discordgo.Session, *discordgo.Connect) {
			slog.Debug("discord gateway connected", "module", "discord", "integration_id", id)
		}),
		g.session.AddHandler(func(*discordgo.Session, *discordgo.Disconnect) { g.onDisconnect() }),
		g.session.AddHandler(func(*discordgo.Session, *discordgo.Resumed) {
			slog.Debug("discord gateway resumed", "module", "discord", "integration_id", id)
		}),
	}
	return func() {
		for _, remove := range removers {
			remove()
		}
	}
}
