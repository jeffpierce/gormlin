package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/bwmarrin/discordgo"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// InboxIngress is the only route from Discord events into Gormlin. The host
// supplies its shared MessageAuthority adapter; this package never dispatches
// a model or writes conversation state itself.
type InboxIngress func(context.Context, seam.DiscordInboxAdmission) error

// GatewayConfig is host-stamped. Remote identity fields are matched exactly
// and are copied into admission provenance, never taken from message content.
type GatewayConfig struct {
	BotToken         string
	Endpoint         seam.SurfaceEndpoint
	Destination      seam.DiscordDestination
	Ingress          InboxIngress
	OnReady          func(seam.DiscordDestination)
	OnError          func(error)
	IsCurrent        func(context.Context, seam.DiscordDestination) bool
	ImportAttachment func(context.Context, RemoteAttachment) (seam.ContentBlock, error)
}

type Gateway struct {
	session *discordgo.Session
	config  GatewayConfig
	mu      sync.Mutex
	remove  func()
	ctx     context.Context
	cancel  context.CancelFunc
	opened  bool
	ready   bool
}

// AttachmentOutcome is a typed, visible result for an attachment the gateway
// has not fetched and verified. The host can replace this outcome with an
// immutable artifact block when bounded attachment ingestion is configured.
type AttachmentOutcome struct {
	AttachmentID string `json:"attachment_id"`
	Filename     string `json:"filename,omitempty"`
	Status       string `json:"status"`
	Cause        string `json:"cause"`
}

type RemoteAttachment struct {
	ID, URL, Filename, ContentType string
	Size                           int64
}

func NewGateway(config GatewayConfig) (*Gateway, error) {
	if config.BotToken == "" || config.Destination.IntegrationID == "" ||
		config.Destination.OperatorID == "" ||
		config.Destination.DMChannelID == "" || config.Ingress == nil {
		return nil, errors.New("Discord gateway requires a token, exact bound identities, and inbox ingress")
	}
	session, err := discordgo.New("Bot " + config.BotToken)
	if err != nil {
		return nil, fmt.Errorf("create Discord gateway session: %w", err)
	}
	// Direct messages only. Discord delivers message content for DMs with the
	// bot without the privileged MESSAGE_CONTENT intent, so requesting it would
	// only add a developer-portal toggle whose absence closes the gateway (4014).
	session.Identify.Intents = discordgo.IntentDirectMessages
	slog.Debug("discord gateway created", "module", "discord", "integration_id", config.Destination.IntegrationID,
		"intents", int(session.Identify.Intents), "binding_revision", config.Destination.BindingRev, "config_revision", config.Destination.ConfigRev)
	return &Gateway{session: session, config: config}, nil
}

// Open attaches the sole accepted-message handler and opens the Gateway. It
// performs network activity only when the host explicitly calls this method.
func (g *Gateway) Open(ctx context.Context) error {
	if ctx == nil {
		return errors.New("Discord gateway requires a lifecycle context")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.opened {
		return nil
	}
	g.ctx, g.cancel = context.WithCancel(ctx)
	g.ready = false
	removeReady := g.session.AddHandler(g.onReady)
	removeMessage := g.session.AddHandler(g.onMessage)
	removeLinks := g.addLinkLogging()
	g.remove = func() { removeMessage(); removeReady(); removeLinks() }
	slog.Debug("discord gateway connecting", "module", "discord", "integration_id", g.config.Destination.IntegrationID)
	if err := g.session.Open(); err != nil {
		g.remove()
		g.remove = nil
		g.cancel()
		g.cancel = nil
		slog.Warn("discord gateway open failed", "module", "discord", "integration_id", g.config.Destination.IntegrationID, "cause", err.Error())
		return fmt.Errorf("open Discord gateway: %w", err)
	}
	g.opened = true
	slog.Debug("discord gateway socket open; waiting for READY", "module", "discord", "integration_id", g.config.Destination.IntegrationID)
	return nil
}

func (g *Gateway) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.remove != nil {
		g.remove()
		g.remove = nil
	}
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	g.opened = false
	g.ready = false
	return g.session.Close()
}

// Destination returns the host-configured destination with the authenticated
// bot ID observed at READY, when setup began without a prior bot ID.
func (g *Gateway) Destination() seam.DiscordDestination {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.config.Destination
}

func (g *Gateway) onReady(session *discordgo.Session, event *discordgo.Ready) {
	if event == nil || event.User == nil || event.User.ID == "" {
		g.stopAfterIdentityFailure()
		g.fail(errors.New("Discord READY did not include an authenticated bot identity"))
		_ = session.Close()
		return
	}
	g.mu.Lock()
	if expected := g.config.Destination.BotID; expected != "" && expected != event.User.ID {
		g.ready = false
		g.mu.Unlock()
		g.stopAfterIdentityFailure()
		g.fail(errors.New("Discord authenticated bot identity does not match the configured identity"))
		_ = session.Close()
		return
	}
	// An empty BotID is allowed only for initial setup. READY supplies the
	// authenticated identity; subsequent sessions must match this pinned value.
	g.config.Destination.BotID = event.User.ID
	destination := g.config.Destination
	g.mu.Unlock()
	slog.Debug("discord READY", "module", "discord", "integration_id", destination.IntegrationID, "bot_id", event.User.ID)
	if err := verifyOperatorDM(session, destination); err != nil {
		g.stopAfterIdentityFailure()
		g.fail(err)
		_ = session.Close()
		return
	}
	g.mu.Lock()
	g.ready = true
	g.mu.Unlock()
	if g.config.OnReady != nil {
		g.config.OnReady(destination)
	}
}

func (g *Gateway) stopAfterIdentityFailure() {
	g.mu.Lock()
	g.ready = false
	g.opened = false
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	g.mu.Unlock()
}

func (g *Gateway) onMessage(session *discordgo.Session, event *discordgo.MessageCreate) {
	if event == nil || event.Message == nil || event.Author == nil {
		return
	}
	m := event.Message
	g.mu.Lock()
	ready := g.ready
	d := g.config.Destination
	ctx := g.ctx
	g.mu.Unlock()
	slog.Debug("discord message received", "module", "discord", "message_id", m.ID, "channel_id", m.ChannelID,
		"author_id", m.Author.ID, "guild_id", m.GuildID, "bot_author", m.Author.Bot, "gateway_ready", ready,
		"attachments", len(m.Attachments), "has_text", m.Content != "")
	if !ready {
		slog.Debug("discord message ignored", "module", "discord", "message_id", m.ID, "reason", "gateway not ready")
		return
	}
	if m.GuildID != "" || m.ChannelID != d.DMChannelID || m.Author.ID != d.OperatorID ||
		m.Author.Bot || m.Author.ID == d.BotID {
		slog.Debug("discord message ignored", "module", "discord", "message_id", m.ID, "reason", "not the bound operator DM",
			"configured_channel_id", d.DMChannelID, "configured_operator_id", d.OperatorID)
		return
	}
	// The DM channel was verified against the operator at READY (verifyOperatorDM).
	if g.config.IsCurrent != nil && !g.config.IsCurrent(ctx, d) {
		slog.Warn("discord message dropped: binding changed", "module", "discord", "message_id", m.ID)
		g.fail(errors.New("Discord integration binding changed before inbound admission"))
		return
	}
	blocks := make([]seam.ContentBlock, 0, 1+len(m.Attachments))
	if m.Content != "" {
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: m.Content})
	}
	var importedBytes int64
	for _, attachment := range m.Attachments {
		remote := RemoteAttachment{ID: attachment.ID, URL: attachment.URL, Filename: attachment.Filename,
			ContentType: attachment.ContentType, Size: int64(attachment.Size)}
		if g.config.ImportAttachment != nil && len(blocks) < 33 && importedBytes+remote.Size <= 32<<20 {
			block, importErr := g.config.ImportAttachment(ctx, remote)
			if importErr == nil {
				blocks = append(blocks, block)
				importedBytes += remote.Size
				continue
			}
		}
		outcome := AttachmentOutcome{AttachmentID: attachment.ID, Filename: attachment.Filename,
			Status: "unavailable", Cause: "attachment was not imported by the configured host artifact store"}
		data, _ := json.Marshal(outcome)
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockResource, Data: data, Filename: attachment.Filename, Size: int64(attachment.Size)})
	}
	if len(blocks) == 0 {
		slog.Debug("discord message ignored", "module", "discord", "message_id", m.ID, "reason", "no text or attachments")
		return
	}
	var routeIntent *seam.DiscordRouteIntent
	if m.MessageReference != nil && m.MessageReference.MessageID != "" {
		routeIntent = &seam.DiscordRouteIntent{RemoteMessageID: m.MessageReference.MessageID}
	}
	if m.Thread != nil && m.Thread.ID != "" {
		if routeIntent == nil {
			routeIntent = &seam.DiscordRouteIntent{}
		}
		routeIntent.RemoteThreadID = m.Thread.ID
	}
	admission := seam.DiscordInboxAdmission{
		Endpoint: g.config.Endpoint,
		Source: seam.DiscordSourceEvent{
			IntegrationID: d.IntegrationID,
			EventID:       m.ID,
			BotID:         d.BotID,
			OperatorID:    d.OperatorID,
			DMChannelID:   d.DMChannelID,
			BindingRev:    d.BindingRev,
			ConfigRev:     d.ConfigRev,
			SourceRef:     "Discord DM",
			RouteIntent:   routeIntent,
		},
		Content: seam.Content{Blocks: blocks},
	}
	if ctx == nil {
		ctx = context.Background()
	}
	err := g.config.Ingress(ctx, admission)
	if err == nil {
		slog.Info("discord message admitted", "module", "discord", "message_id", m.ID, "channel_id", m.ChannelID,
			"reply_to_message_id", routeMessageID(routeIntent), "blocks", len(blocks))
	}
	if err != nil {
		slog.Warn("discord inbox ingress refused", "module", "discord", "message_id", m.ID, "cause", err.Error())
		// Do not expose the callback's arbitrary error text; it may contain
		// message bodies, tokens, or other remote payload. Keep only its type.
		g.fail(fmt.Errorf("Discord inbox ingress failed (%T)", err))
	}
}

func (g *Gateway) fail(err error) {
	if g.config.OnError != nil {
		g.config.OnError(err)
		return
	}
	slog.Warn("Discord gateway event failed", "cause", err.Error())
}
