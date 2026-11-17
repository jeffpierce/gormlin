package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/discord"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

func composeDiscordHost(ctx context.Context, w *windowStartup, d windowDeps, ingress discord.InboxIngress,
	logger *slog.Logger, admin *discord.Admin) (*discord.Admin, *discord.Host, error) {
	if admin == nil {
		admin = discord.NewAdmin(d.homes, logger)
	}
	var artifactStore objects.Store
	if w.objects != nil {
		artifactStore = *w.objects
	}
	host, err := discord.NewHost(ctx, admin, w.store, w.surface.Endpoint, ingress,
		discord.ObjectAttachmentImporter(artifactStore), logger, discord.ObjectAttachmentReader(artifactStore))
	return admin, host, err
}

// followDiscordWork wakes the Discord host when a conversation writes
// something it may project (an answer's frames) or settle (an inbox item).
func followDiscordWork(lifetime context.Context, hub *statewatch.Hub, host *discord.Host) {
	if host == nil {
		return
	}
	work := hub.Subscribe(seam.StateTopicConversationActivity, seam.StateTopicConversationFrames, seam.StateTopicConversationInbox)
	go func() {
		defer work.Close()
		for {
			select {
			case <-lifetime.Done():
				return
			case <-work.C():
				host.WorkChanged()
			}
		}
	}()
}

func (n *windowNormal) composeDiscord(w *windowStartup, d windowDeps) error {
	ingress := func(ctx context.Context, admission seam.DiscordInboxAdmission) error {
		_, err := n.authority.SubmitDiscordInbox(ctx, admission)
		return err
	}
	if n.discordHost == nil {
		retainedAdmin, _ := n.deps.DiscordAdmin.(*discord.Admin)
		admin, host, err := composeDiscordHost(w.ctx, w, d, ingress, w.log, retainedAdmin)
		// Retain outputs before inspecting the error; a live host is never
		// discarded merely because attaching its alert consumer fails.
		n.discordHost = host
		n.deps.DiscordAdmin, n.deps.DiscordDelivery = admin, host
		if err != nil {
			return err
		}
		followDiscordWork(w.ctx, n.stateHub, host)
	}
	if alertsHost, ok := n.alerts.(interface {
		AttachDiscord(context.Context, *discord.Host, *slog.Logger) error
	}); ok {
		return alertsHost.AttachDiscord(w.ctx, n.discordHost, w.log)
	}
	return nil
}
