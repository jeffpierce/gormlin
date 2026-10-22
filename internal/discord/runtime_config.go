package discord

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Admin) ReadRuntimeConfig(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.DiscordAdminSettings, string, error) {
	settings, err := a.ReadDiscordAdmin(ctx, endpoint)
	if err != nil || !settings.Enabled {
		return settings, "", err
	}
	if settings.CredentialReference == "" {
		return settings, "", discordError(seam.CodeProtocolUnqualified, "discord_credential_unavailable", "The enabled Discord integration has no protected credential reference.")
	}
	token, err := a.keyring.Get(credentialService, string(settings.CredentialReference))
	return settings, token, err
}
