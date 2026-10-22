package discord

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/zalando/go-keyring"
)

const credentialService = "gormlin-discord-bot"

type endpointValidator func(context.Context, seam.SurfaceEndpoint) error

type Admin struct {
	ledger   *ledger.Ledger
	keyring  keyring.Keyring
	validate endpointValidator
	log      *slog.Logger
}

func NewAdmin(l *ledger.Ledger, validate endpointValidator, logger *slog.Logger) *Admin {
	if logger == nil {
		logger = slog.Default()
	}
	return &Admin{ledger: l, keyring: keyringAdapter{}, validate: validate, log: logger}
}

func (a *Admin) ReadDiscordAdmin(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.DiscordAdminSettings, error) {
	var out seam.DiscordAdminSettings
	if err := a.validateEndpoint(ctx, endpoint); err != nil {
		return out, err
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	settings, err := readSettings(ctx, tx, endpoint.PrincipalID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.DiscordAdminSettings{ConnectionState: "disconnected"}, nil
	}
	if err != nil {
		return out, err
	}
	if settings.CredentialReference != "" {
		if _, err = a.keyring.Get(credentialService, string(settings.CredentialReference)); err != nil {
			settings.Configured = false
			if settings.Enabled {
				settings.ConnectionState = "credential_unavailable"
				settings.Cause = "The protected Discord credential is unavailable from the OS credential store."
			}
		}
	}
	return settings, nil
}

func (a *Admin) ApplyDiscordAdmin(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.DiscordAdminApply) (seam.DiscordAdminReceipt, error) {
	if err := a.validateEndpoint(ctx, endpoint); err != nil {
		return seam.DiscordAdminReceipt{}, err
	}
	if err := validateApply(command); err != nil {
		return seam.DiscordAdminReceipt{}, err
	}
	digest, err := applyDigest(command)
	if err != nil {
		return seam.DiscordAdminReceipt{}, err
	}
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.DiscordAdminReceipt{}, err
	}
	defer tx.Rollback()
	var previousDigest, priorJSON string
	err = tx.QueryRow(ctx, `SELECT request_digest,receipt_json FROM discord_admin_commands WHERE principal_id=? AND command_id=?`,
		string(endpoint.PrincipalID), string(command.CommandID)).Scan(&previousDigest, &priorJSON)
	if err == nil {
		if previousDigest != digest {
			return seam.DiscordAdminReceipt{}, discordError(seam.CodeConversationActionConflict, "discord_command_reused", "This Discord settings command identity was already used with different settings.")
		}
		var receipt seam.DiscordAdminReceipt
		if err = json.Unmarshal([]byte(priorJSON), &receipt); err != nil {
			return receipt, err
		}
		return receipt, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.DiscordAdminReceipt{}, err
	}
	previous, err := readSettings(ctx, tx, endpoint.PrincipalID)
	if errors.Is(err, sql.ErrNoRows) {
		previous = seam.DiscordAdminSettings{ConnectionState: "disconnected"}
	} else if err != nil {
		return seam.DiscordAdminReceipt{}, err
	}
	if previous.Revision != command.ExpectedRevision {
		return seam.DiscordAdminReceipt{}, discordError(seam.CodeConversationActionConflict, "discord_revision_changed", "Discord settings changed. Refresh them before applying another update.")
	}
	newRef, newGeneration, oldRef := previous.CredentialReference, previous.CredentialGeneration, previous.CredentialReference
	if command.ReplaceCredential {
		newRef = seam.NewOpaqueID()
		newGeneration++
		if err = a.keyring.Set(credentialService, string(newRef), command.BotToken); err != nil {
			return seam.DiscordAdminReceipt{}, fmt.Errorf("store Discord bot credential in OS credential manager: %w", err)
		}
	} else if command.Enabled && (newRef == "" || !a.credentialAvailable(newRef)) {
		return seam.DiscordAdminReceipt{}, discordError(seam.CodeProtocolUnqualified, "discord_credential_required", "Enable Discord only after a bot token is saved in the OS credential manager.")
	}
	state := "disconnected"
	if command.Enabled {
		state = "connecting"
	}
	now := time.Now().UTC()
	integrationID := previous.IntegrationID
	if integrationID == "" {
		integrationID = seam.NewOpaqueID()
	}
	next := seam.DiscordAdminSettings{IntegrationID: integrationID, Revision: previous.Revision + 1, Enabled: command.Enabled,
		Configured: newRef != "", OperatorID: command.OperatorID, DMChannelID: command.DMChannelID,
		BotID: previous.BotID, CredentialReference: newRef, CredentialGeneration: newGeneration,
		BindingRevision: previous.BindingRevision, ConnectionState: state}
	if next.OperatorID != previous.OperatorID || next.DMChannelID != previous.DMChannelID {
		next.BindingRevision++
		next.BotID = ""
	}
	if command.ReplaceCredential || next.BindingRevision != previous.BindingRevision || next.Enabled != previous.Enabled {
		next.ObservedAt = time.Time{}
		next.Cause = ""
	}
	if next.BindingRevision == 0 && (next.OperatorID != "" || next.DMChannelID != "") {
		next.BindingRevision = 1
	}
	if err = writeSettings(ctx, tx, endpoint.PrincipalID, next); err != nil {
		if command.ReplaceCredential {
			_ = a.keyring.Delete(credentialService, string(newRef))
		}
		return seam.DiscordAdminReceipt{}, err
	}
	receipt := seam.DiscordAdminReceipt{CommandID: command.CommandID, Outcome: "saved",
		Message: "Discord settings saved. Connection state will be reported separately by the host.", Revision: next.Revision,
		CredentialReference: newRef, CredentialGeneration: newGeneration}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		return seam.DiscordAdminReceipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO discord_admin_commands(principal_id,command_id,request_digest,receipt_json,created_at) VALUES(?,?,?,?,?)`,
		string(endpoint.PrincipalID), string(command.CommandID), digest, string(receiptJSON), now.Format(time.RFC3339Nano))
	if err != nil {
		if command.ReplaceCredential {
			_ = a.keyring.Delete(credentialService, string(newRef))
		}
		return seam.DiscordAdminReceipt{}, err
	}
	if err = tx.Commit(); err != nil {
		if command.ReplaceCredential {
			_ = a.keyring.Delete(credentialService, string(newRef))
		}
		return seam.DiscordAdminReceipt{}, err
	}
	if command.ReplaceCredential && oldRef != "" {
		_ = a.keyring.Delete(credentialService, string(oldRef))
	}
	a.log.Info("discord admin settings saved", "module", "discord", "principal_id", endpoint.PrincipalID,
		"integration_id", next.IntegrationID, "revision", next.Revision, "enabled", next.Enabled,
		"credential_generation", next.CredentialGeneration, "binding_revision", next.BindingRevision)
	return receipt, nil
}

// RecordConnectionObservation stores only safe session identity/state. The
// config revision fences a delayed Gateway callback from replacing newer state.
func (a *Admin) RecordConnectionObservation(ctx context.Context, endpoint seam.SurfaceEndpoint, configRevision uint64,
	bindingRevision int64, botID, state, cause string) error {
	if err := a.validateEndpoint(ctx, endpoint); err != nil {
		return err
	}
	if len(botID) > 128 || len(cause) > 500 || !validConnectionState(state) {
		return discordError(seam.CodeProtocolUnqualified, "discord_observation_invalid", "The Discord connection observation is malformed.")
	}
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var currentRevision uint64
	var currentBinding int64
	var enabled bool
	err = tx.QueryRow(ctx, `SELECT config_revision,binding_revision,enabled FROM discord_admin_config WHERE principal_id=?`, string(endpoint.PrincipalID)).Scan(&currentRevision, &currentBinding, &enabled)
	if err != nil {
		return err
	}
	if currentRevision != configRevision || currentBinding != bindingRevision {
		return discordError(seam.CodeConversationActionConflict, "discord_observation_stale", "This Discord session belongs to an older configuration revision.")
	}
	if !enabled && state != "disconnected" {
		return discordError(seam.CodeProtocolUnqualified, "discord_observation_disabled", "A disabled Discord integration cannot report an active session.")
	}
	_, err = tx.Exec(ctx, `UPDATE discord_admin_config SET bot_id=?,binding_revision=?,connection_state=?,observed_at=?,cause=? WHERE principal_id=?`,
		botID, bindingRevision, state, time.Now().UTC().Format(time.RFC3339Nano), cause, string(endpoint.PrincipalID))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (a *Admin) IsCurrentBinding(ctx context.Context, endpoint seam.SurfaceEndpoint, destination seam.DiscordDestination) bool {
	settings, err := a.ReadDiscordAdmin(ctx, endpoint)
	return err == nil && settings.Enabled && settings.IntegrationID == destination.IntegrationID &&
		settings.Revision == uint64(destination.ConfigRev) &&
		settings.BindingRevision == destination.BindingRev && settings.OperatorID == destination.OperatorID &&
		settings.DMChannelID == destination.DMChannelID && (settings.BotID == "" || settings.BotID == destination.BotID)
}

func validConnectionState(state string) bool {
	switch state {
	case "disconnected", "connecting", "connected", "reconnecting", "failed", "credential_unavailable":
		return true
	default:
		return false
	}
}

func (a *Admin) credentialAvailable(ref seam.OpaqueID) bool {
	_, err := a.keyring.Get(credentialService, string(ref))
	return err == nil
}

func (a *Admin) validateEndpoint(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	if a.validate == nil || endpoint.EndpointID == "" || endpoint.PrincipalID == "" || endpoint.Generation < 1 {
		return discordError(seam.CodeAttachmentStale, "discord_endpoint_missing", "Discord settings require the current host endpoint.")
	}
	return a.validate(ctx, endpoint)
}

func validateApply(command seam.DiscordAdminApply) error {
	if command.CommandID == "" || command.ReplaceCredential != (command.BotToken != "") {
		return discordError(seam.CodeProtocolUnqualified, "discord_apply_invalid", "Discord settings require a command identity and an explicit token replacement when a token is provided.")
	}
	for _, value := range []string{command.OperatorID, command.DMChannelID} {
		if strings.TrimSpace(value) != value || len(value) > 128 {
			return discordError(seam.CodeProtocolUnqualified, "discord_identity_invalid", "Discord user and channel identities must be trimmed opaque IDs of at most 128 characters.")
		}
	}
	if command.Enabled && (command.OperatorID == "" || command.DMChannelID == "") {
		return discordError(seam.CodeProtocolUnqualified, "discord_binding_required", "Enable Discord only after binding one operator and one direct-message channel.")
	}
	return nil
}

func applyDigest(command seam.DiscordAdminApply) (string, error) {
	raw, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
