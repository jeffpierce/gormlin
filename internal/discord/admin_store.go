package discord

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type settingsReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func discordError(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/discord", Type: reason}}
}

func readSettings(ctx context.Context, tx settingsReader, principal seam.OpaqueID) (seam.DiscordAdminSettings, error) {
	var out seam.DiscordAdminSettings
	var integrationID, ref, observed string
	var enabled int
	err := tx.QueryRow(ctx, `SELECT integration_id,config_revision,enabled,operator_id,dm_channel_id,bot_id,
		credential_reference_id,credential_generation,binding_revision,connection_state,COALESCE(observed_at,''),cause
		FROM discord_admin_config WHERE principal_id=?`, string(principal)).Scan(
		&integrationID, &out.Revision, &enabled, &out.OperatorID, &out.DMChannelID, &out.BotID,
		&ref, &out.CredentialGeneration, &out.BindingRevision, &out.ConnectionState, &observed, &out.Cause)
	if err != nil {
		return out, err
	}
	out.IntegrationID, out.CredentialReference, out.Enabled = seam.OpaqueID(integrationID), seam.OpaqueID(ref), enabled != 0
	out.Configured = ref != ""
	if observed != "" {
		out.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
	}
	return out, err
}

func writeSettings(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, settings seam.DiscordAdminSettings) error {
	var observed any
	if !settings.ObservedAt.IsZero() {
		observed = settings.ObservedAt.Format(time.RFC3339Nano)
	}
	_, err := tx.Exec(ctx, `INSERT INTO discord_admin_config(principal_id,integration_id,config_revision,enabled,operator_id,dm_channel_id,bot_id,
		credential_reference_id,credential_generation,binding_revision,connection_state,observed_at,cause)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(principal_id) DO UPDATE SET integration_id=excluded.integration_id,
		config_revision=excluded.config_revision,enabled=excluded.enabled,operator_id=excluded.operator_id,dm_channel_id=excluded.dm_channel_id,
		bot_id=excluded.bot_id,credential_reference_id=excluded.credential_reference_id,credential_generation=excluded.credential_generation,
		binding_revision=excluded.binding_revision,connection_state=excluded.connection_state,observed_at=excluded.observed_at,cause=excluded.cause`,
		string(principal), string(settings.IntegrationID), settings.Revision, settings.Enabled, settings.OperatorID, settings.DMChannelID,
		settings.BotID, string(settings.CredentialReference), settings.CredentialGeneration, settings.BindingRevision,
		settings.ConnectionState, observed, settings.Cause)
	return err
}
