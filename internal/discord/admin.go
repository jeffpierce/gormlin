package discord

import (
	"context"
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
	ledger   *ledger.Ledger // only for l.Homes(); wave C replaces it with *homes.Homes
	keyring  keyring.Keyring
	validate endpointValidator
	log      *slog.Logger
	st       adminState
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
	a.st.mu.Lock()
	settings, _, err := a.currentLocked(endpoint.PrincipalID)
	a.st.mu.Unlock()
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
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	previous, _, err := a.currentLocked(endpoint.PrincipalID)
	if err != nil {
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
		next.ObservedAt, next.Cause = time.Time{}, ""
	} else {
		next.ObservedAt, next.Cause = previous.ObservedAt, previous.Cause
	}
	if next.BindingRevision == 0 && (next.OperatorID != "" || next.DMChannelID != "") {
		next.BindingRevision = 1
	}
	if err = a.saveLocked(endpoint.PrincipalID, next); err != nil {
		if command.ReplaceCredential {
			_ = a.keyring.Delete(credentialService, string(newRef))
		}
		a.log.Error("discord admin settings save failed", "module", "discord", "principal_id", endpoint.PrincipalID, "command_id", command.CommandID, "cause", err.Error())
		return seam.DiscordAdminReceipt{}, err
	}
	if command.ReplaceCredential && oldRef != "" {
		_ = a.keyring.Delete(credentialService, string(oldRef))
	}
	a.log.Info("discord admin settings saved", "module", "discord", "principal_id", endpoint.PrincipalID,
		"integration_id", next.IntegrationID, "revision", next.Revision, "enabled", next.Enabled,
		"credential_generation", next.CredentialGeneration, "binding_revision", next.BindingRevision, "command_id", command.CommandID)
	return seam.DiscordAdminReceipt{CommandID: command.CommandID, Outcome: "saved",
		Message: "Discord settings saved. Connection state will be reported separately by the host.", Revision: next.Revision,
		CredentialReference: newRef, CredentialGeneration: newGeneration}, nil
}

// RecordConnectionObservation keeps only safe session identity/state in
// memory. The config revision fences a delayed Gateway callback from replacing
// newer state.
func (a *Admin) RecordConnectionObservation(ctx context.Context, endpoint seam.SurfaceEndpoint, configRevision uint64,
	bindingRevision int64, botID, state, cause string) error {
	if err := a.validateEndpoint(ctx, endpoint); err != nil {
		return err
	}
	if len(botID) > 128 || len(cause) > 500 || !validConnectionState(state) {
		return discordError(seam.CodeProtocolUnqualified, "discord_observation_invalid", "The Discord connection observation is malformed.")
	}
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	current, present, err := a.currentLocked(endpoint.PrincipalID)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("discord: no saved settings to observe")
	}
	if current.Revision != configRevision || current.BindingRevision != bindingRevision {
		return discordError(seam.CodeConversationActionConflict, "discord_observation_stale", "This Discord session belongs to an older configuration revision.")
	}
	if !current.Enabled && state != "disconnected" {
		return discordError(seam.CodeProtocolUnqualified, "discord_observation_disabled", "A disabled Discord integration cannot report an active session.")
	}
	current.BotID, current.ConnectionState, current.ObservedAt, current.Cause = botID, state, time.Now().UTC(), cause
	a.st.settings = current
	return nil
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
