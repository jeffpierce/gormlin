package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/discord"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func composeDiscordHost(ctx context.Context, w *windowStartup, d windowDeps, ingress discord.InboxIngress,
	logger *slog.Logger) (*discord.Admin, *discord.Host, error) {
	admin := discord.NewAdmin(d.ledger, func(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
		read, err := d.ledger.BeginRead(ctx)
		if err != nil {
			return err
		}
		defer read.Close()
		return w.store.ValidateEndpointReadTx(ctx, read, endpoint)
	}, logger)
	var artifactStore objects.Store
	if w.objects != nil {
		artifactStore = *w.objects
	}
	host, err := discord.NewHost(ctx, admin, w.store, w.surface.Endpoint, ingress,
		discord.ObjectAttachmentImporter(artifactStore), logger, discord.ObjectAttachmentReader(artifactStore))
	if err != nil {
		return nil, nil, err
	}
	return admin, host, nil
}

func (n *windowNormal) composeDiscord(w *windowStartup, d windowDeps) error {
	ingress := func(ctx context.Context, admission seam.DiscordInboxAdmission) error {
		_, err := n.authority.SubmitDiscordInbox(ctx, admission)
		return err
	}
	admin, host, err := composeDiscordHost(w.ctx, w, d, ingress, w.log)
	if err == nil {
		if alertsHost, ok := n.alerts.(interface {
			AttachDiscord(context.Context, *discord.Host, *slog.Logger) error
		}); ok {
			if err = alertsHost.AttachDiscord(w.ctx, host, w.log); err != nil {
				_ = host.Close()
				return err
			}
		}
		n.discordHost = host
		n.deps.DiscordAdmin = admin
		n.deps.DiscordDelivery = host
	}
	return err
}
