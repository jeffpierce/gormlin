package discord

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AlertDestination reads the same protected integration configuration that
// owns the conversation transport. It never reads or returns the token.
func (h *Host) AlertDestination(ctx context.Context) (seam.DiscordDestination, bool, bool, int64, error) {
	settings, err := h.admin.ReadDiscordAdmin(ctx, h.endpoint)
	if err != nil {
		return seam.DiscordDestination{}, false, false, 0, err
	}
	destination := seam.DiscordDestination{IntegrationID: settings.IntegrationID, BotID: settings.BotID,
		OperatorID: settings.OperatorID, DMChannelID: settings.DMChannelID,
		BindingRev: settings.BindingRevision, ConfigRev: int64(settings.Revision)}
	h.mu.Lock()
	ready := h.ready && h.settings.Revision == settings.Revision && h.settings.CredentialGeneration == settings.CredentialGeneration
	if ready {
		destination = h.dest
	}
	h.mu.Unlock()
	configured := settings.Enabled && settings.CredentialReference != ""
	return destination, configured, ready, settings.CredentialGeneration, nil
}

// SendAlert shares the authenticated session, but creates no canonical frame.
// The caller owns the distinct event/channel receipt and never retries an
// ambiguous create.
func (h *Host) SendAlert(ctx context.Context, destination seam.DiscordDestination, event seam.AlertEvent) (string, string, string, time.Duration) {
	h.mu.Lock()
	if !h.ready || h.gateway == nil || !sameAlertDestination(h.dest, destination) {
		h.mu.Unlock()
		return "pending", "", "The pinned Discord destination is not the currently authenticated binding.", 2 * time.Second
	}
	session, settings := h.gateway.session, h.settings
	h.mu.Unlock()
	if !h.admin.IsCurrentBinding(ctx, h.endpoint, destination) {
		return "pending", "", "Discord configuration changed; the retained notification was not redirected.", 2 * time.Second
	}
	title, detail := alertText(event.EventKind)
	content := title + "\n" + detail + "\nEvent: " + event.ID + "\n[Open this exact Gormlin event](<" + alerts.ToastLaunchArgument(event) + ">)"
	if len([]rune(content)) > 1900 {
		content = string([]rune(content)[:1900])
	}
	nonce := notificationNonce(destination.IntegrationID, event.ID)
	body := map[string]any{"content": content, "nonce": nonce, "enforce_nonce": true,
		"allowed_mentions": map[string]any{"parse": []string{}}}
	endpoint := discordgo.EndpointChannelMessages(destination.DMChannelID)
	response, err := session.RequestWithBucketID(http.MethodPost, endpoint, body, endpoint,
		discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false), discordgo.WithRestRetries(0))
	if err != nil {
		result := classifyDiscordRESTError(DiscordRESTResult{}, err)
		return result.Status, "", result.Cause, result.RetryAfter
	}
	var message discordgo.Message
	if err = json.Unmarshal(response, &message); err != nil || message.ID == "" {
		return "interrupted", "", "Discord accepted the request without a usable notification message ID.", 0
	}
	h.log.Info("Discord alert delivered", "module", "alerts", "receipt", true, "event_id", event.ID,
		"event_kind", event.EventKind, "integration_id", destination.IntegrationID,
		"config_revision", settings.Revision, "credential_generation", settings.CredentialGeneration)
	return "delivered", message.ID, "", 0
}

func sameAlertDestination(a, b seam.DiscordDestination) bool {
	return a.IntegrationID == b.IntegrationID && a.BotID == b.BotID && a.OperatorID == b.OperatorID &&
		a.DMChannelID == b.DMChannelID && a.BindingRev == b.BindingRev && a.ConfigRev == b.ConfigRev
}

func notificationNonce(integration seam.OpaqueID, eventID string) string {
	digest := sha256.Sum256([]byte(string(integration) + "\x00" + eventID))
	return hex.EncodeToString(digest[:12])
}

func alertText(kind seam.AlertEventKind) (string, string) {
	switch kind {
	case seam.AlertTaskHolding:
		return "Gormlin needs a ruling", "A task is parked on an operator hold. Open Gormlin to review its exact saved target."
	case seam.AlertCeilingReached:
		return "Provider request ceiling reached", "A request lane reached its configured ceiling. New dispatch is held."
	case seam.AlertTaskFailed:
		return "Gormlin task failed", "A retained task attempt failed. Open Gormlin to inspect its receipt."
	case seam.AlertDAGComplete:
		return "Gormlin work completed", "A retained work run completed. Open Gormlin to inspect the result."
	case seam.AlertDAGParked:
		return "Gormlin work parked", "A retained work run is parked. Open Gormlin to inspect its current state."
	default:
		return "Gormlin alert", "A new retained operator alert is available in Gormlin."
	}
}

var _ interface {
	AlertDestination(context.Context) (seam.DiscordDestination, bool, bool, int64, error)
	SendAlert(context.Context, seam.DiscordDestination, seam.AlertEvent) (string, string, string, time.Duration)
} = (*Host)(nil)
