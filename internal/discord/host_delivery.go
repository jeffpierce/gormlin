package discord

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// deliverOne sends at most one delivery. sent reports that one went out (more
// may be behind it); retryAt is when a rate-limited delivery may go again;
// failed reports that the projection or a receipt could not be read or written.
func (h *Host) deliverOne() (sent bool, retryAt time.Time, failed bool) {
	h.mu.Lock()
	if !h.ready || h.gateway == nil || !h.settings.Enabled {
		h.mu.Unlock()
		return false, time.Time{}, false
	}
	destination, settings, session := h.dest, h.settings, h.gateway.session
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(h.ctx, 20*time.Second)
	defer cancel()
	deliveries, err := h.sink.EnqueueDiscordFrames(ctx, h.endpoint, destination, 100)
	if err != nil {
		h.log.Warn("discord frame projection unavailable", "module", "discord", "effect", "no Discord frames are sent this pass", "integration_id", destination.IntegrationID,
			"error_type", "projection_read", "error", err.Error())
		return false, time.Time{}, true
	}
	if len(deliveries) == 0 {
		// A rate-limited delivery that is not due yet blocks the binding; the
		// next look is armed for its retry time.
		if waiting, ok := h.sink.(interface {
			DiscordRetryAt(seam.SurfaceEndpoint, seam.DiscordDestination) time.Time
		}); ok {
			return false, waiting.DiscordRetryAt(h.endpoint, destination), false
		}
		return false, time.Time{}, false
	}
	delivery := deliveries[0]
	h.log.Debug("discord delivery selected", "module", "discord", "delivery_id", delivery.DeliveryID,
		"conversation_id", delivery.ConversationID, "chunks", len(delivery.Chunks), "status", delivery.Status)
	if !sameRemoteDestination(delivery.Destination, destination) {
		h.log.Debug("discord delivery retained for its pinned destination", "module", "discord", "delivery_id", delivery.DeliveryID,
			"pinned_binding_revision", delivery.Destination.BindingRev, "active_binding_revision", destination.BindingRev)
		return false, time.Time{}, false
	}
	attempt := delivery
	attempt.Status, attempt.AttemptID = "sending", seam.NewOpaqueID()
	attempt.ObservedConfigRevision, attempt.CredentialGeneration = int64(settings.Revision), settings.CredentialGeneration
	attempt.AttemptedAt = time.Now().UTC()
	if err = h.sink.RecordDiscordDelivery(ctx, h.endpoint, attempt); err != nil {
		h.log.Warn("discord delivery attempt could not be recorded", "module", "discord", "effect", "the Discord delivery is not attempted this pass", "delivery_id", delivery.DeliveryID,
			"error_type", "attempt_receipt", "error", err.Error())
		return false, time.Time{}, true
	}
	result := (DiscordRESTSender{Session: session, ReadArtifact: h.readArtifact}).Send(ctx, attempt)
	finished := attempt
	finished.Status, finished.RemoteMessageIDs, finished.Cause = result.Status, result.RemoteMessageIDs, result.Cause
	if result.Status == "pending" {
		delay := result.RetryAfter
		if delay <= 0 {
			delay = 2 * time.Second
		}
		finished.NextAttemptAt = time.Now().UTC().Add(delay)
	}
	if err = h.sink.RecordDiscordDelivery(ctx, h.endpoint, finished); err != nil {
		h.log.Error("discord delivery result could not be confirmed", "module", "discord", "effect", "the confirmed remote IDs are retained and the exact local receipt will be reconciled before any later projection; no REST retry is started here", "delivery_id", delivery.DeliveryID,
			"status", result.Status, "error_type", "result_receipt", "error", err.Error())
		return true, time.Time{}, true
	}
	level := slog.LevelInfo
	if result.Status != "delivered" {
		level = slog.LevelWarn
	}
	h.log.Log(h.ctx, level, "discord delivery observed", "module", "discord", "delivery_id", delivery.DeliveryID,
		"conversation_id", delivery.ConversationID, "sequence", delivery.Sequence, "status", result.Status,
		"channel_id", delivery.Destination.DMChannelID, "remote_message_ids", result.RemoteMessageIDs,
		"cause", result.Cause, "credential_generation", settings.CredentialGeneration)
	if result.Status == "pending" {
		// Rate-limited: nothing else is projected for this binding until it goes.
		return false, finished.NextAttemptAt, false
	}
	return true, time.Time{}, false
}

func sameRemoteDestination(a, b seam.DiscordDestination) bool {
	return a.IntegrationID == b.IntegrationID && a.BotID == b.BotID && a.OperatorID == b.OperatorID &&
		a.DMChannelID == b.DMChannelID && a.BindingRev == b.BindingRev
}
