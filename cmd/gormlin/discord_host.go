package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/discord"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	}
	if alertsHost, ok := n.alerts.(interface {
		AttachDiscord(context.Context, *discord.Host, *slog.Logger) error
	}); ok {
		return alertsHost.AttachDiscord(w.ctx, n.discordHost, w.log)
	}
	return nil
}
