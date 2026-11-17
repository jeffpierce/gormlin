package discord

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	firstReconnectWait = 30 * time.Second
	maxReconnectWait   = 10 * time.Minute
)

// connectionLost handles a gateway socket that closed after opening. A close
// code that retrying cannot fix (bad token, disallowed intents) stops retries
// until the settings are saved again; anything else retries with a doubling
// wait bounded by maxReconnectWait, so identify calls stay well inside
// Discord's daily limit.
func (h *Host) connectionLost(settings seam.DiscordAdminSettings, lost *Gateway, cause error) {
	h.mu.Lock()
	if h.gateway != lost {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	_ = h.stopGateway()
	h.observeFailure(settings, cause)
	if IsFatalGatewayClose(cause) {
		h.markFailed(settings)
	} else {
		h.scheduleReconnect(settings, cause)
	}
	h.sessionChanged()
}

func (h *Host) scheduleReconnect(settings seam.DiscordAdminSettings, cause error) {
	if h.ctx.Err() != nil {
		return
	}
	h.mu.Lock()
	firstFailure := h.reconnectWait == 0
	wait := h.reconnectWait * 2
	if wait == 0 {
		wait = firstReconnectWait
	}
	if wait > maxReconnectWait {
		wait = maxReconnectWait
	}
	h.reconnectWait = wait
	h.retryAt, h.retryRevision, h.retryGeneration = time.Now().Add(wait), settings.Revision, settings.CredentialGeneration
	h.mu.Unlock()
	level := slog.LevelDebug
	if firstFailure {
		level = slog.LevelWarn
	}
	h.log.Log(h.ctx, level, "discord will reconnect", "module", "discord", "config_revision", settings.Revision,
		"retry_in", wait.String(), "effect", "Discord is disconnected until it reconnects", "cause", cause.Error())
}

// waitingToReconnect reports whether a lost connection of exactly these
// settings is still inside its wait.
func (h *Host) waitingToReconnect(settings seam.DiscordAdminSettings) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.retryRevision == settings.Revision && h.retryGeneration == settings.CredentialGeneration && time.Now().Before(h.retryAt)
}
