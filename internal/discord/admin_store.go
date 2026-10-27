package discord

import (
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const settingsSection = "discord"

func discordError(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/discord", Type: reason}}
}

// savedSettings is the settings.json "discord" section: the operator binding and
// the credential locator. The bot token itself lives in the OS credential
// manager. Revision, connection state and observation are per process.
type savedSettings struct {
	PrincipalID          seam.OpaqueID `json:"principal_id"`
	IntegrationID        seam.OpaqueID `json:"integration_id"`
	Enabled              bool          `json:"enabled"`
	OperatorID           string        `json:"operator_id"`
	DMChannelID          string        `json:"dm_channel_id"`
	BotID                string        `json:"bot_id,omitempty"`
	CredentialReference  seam.OpaqueID `json:"credential_reference_id,omitempty"`
	CredentialGeneration int64         `json:"credential_generation,omitempty"`
	BindingRevision      int64         `json:"binding_revision,omitempty"`
}

// adminState is the live view of the saved section plus the per-process
// revision fence and connection observation.
type adminState struct {
	mu       sync.Mutex
	loaded   bool
	owner    seam.OpaqueID
	present  bool
	settings seam.DiscordAdminSettings
}

// loadLocked reads the saved section once; the first read after start sets the
// in-process revision fence to 1. A read error is returned and retried later.
func (a *Admin) loadLocked() error {
	if a.st.loaded {
		return nil
	}
	var saved savedSettings
	found, err := a.ledger.Homes().Settings.Read(settingsSection, &saved)
	if err != nil {
		return fmt.Errorf("discord: read saved settings: %w", err)
	}
	a.st.loaded = true
	if found && saved.IntegrationID != "" {
		a.st.owner, a.st.present = saved.PrincipalID, true
		a.st.settings = seam.DiscordAdminSettings{IntegrationID: saved.IntegrationID, Revision: 1, Enabled: saved.Enabled,
			Configured: saved.CredentialReference != "", OperatorID: saved.OperatorID, DMChannelID: saved.DMChannelID, BotID: saved.BotID,
			CredentialReference: saved.CredentialReference, CredentialGeneration: saved.CredentialGeneration,
			BindingRevision: saved.BindingRevision, ConnectionState: "disconnected"}
	}
	a.log.Info("discord settings loaded", "module", "discord", "found", found, "enabled", a.st.settings.Enabled)
	return nil
}

// currentLocked returns the settings for this principal, or the empty,
// disconnected settings when none were saved for it.
func (a *Admin) currentLocked(principal seam.OpaqueID) (seam.DiscordAdminSettings, bool, error) {
	if err := a.loadLocked(); err != nil {
		return seam.DiscordAdminSettings{}, false, err
	}
	if !a.st.present || a.st.owner != principal {
		return seam.DiscordAdminSettings{ConnectionState: "disconnected"}, false, nil
	}
	return a.st.settings, true, nil
}

func (a *Admin) saveLocked(principal seam.OpaqueID, settings seam.DiscordAdminSettings) error {
	saved := savedSettings{PrincipalID: principal, IntegrationID: settings.IntegrationID, Enabled: settings.Enabled,
		OperatorID: settings.OperatorID, DMChannelID: settings.DMChannelID, BotID: settings.BotID,
		CredentialReference: settings.CredentialReference, CredentialGeneration: settings.CredentialGeneration,
		BindingRevision: settings.BindingRevision}
	if err := a.ledger.Homes().Settings.Write(settingsSection, saved); err != nil {
		return fmt.Errorf("discord: save settings: %w", err)
	}
	a.st.owner, a.st.present, a.st.settings = principal, true, settings
	return nil
}
