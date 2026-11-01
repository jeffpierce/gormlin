package alerts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// NotificationNonce is the Discord nonce of an event's notification. It is a
// function of the integration and the event, so a create sent again after a
// restart carries the nonce of the one that may already have reached Discord,
// and Discord answers with the existing message instead of posting a second.
func NotificationNonce(integration seam.OpaqueID, eventID string) string {
	digest := sha256.Sum256([]byte(string(integration) + "\x00" + eventID))
	return hex.EncodeToString(digest[:12])
}

// sameAlertChannel is the part of a destination a nonce is scoped to.
func sameAlertChannel(a, b seam.DiscordDestination) bool {
	return a.IntegrationID == b.IntegrationID && a.DMChannelID == b.DMChannelID
}

// holdSendingDiscordForResend turns every Discord notice whose last line is
// sending (its create was in flight when the last process ended) back into a
// pending one that remembers the destination its sending line pinned. The
// delivery loop sends it again with the same nonce, and that send writes the
// usual sending and terminal lines. It returns how many it held.
func (s *Store) holdSendingDiscordForResend() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for key, d := range s.deliveries {
		eventID, channel, _ := strings.Cut(key, "\x00")
		if channel != string(seam.AlertDiscord) || d.State != "sending" {
			continue
		}
		cause := "Gormlin stopped while the Discord notification was being created; it is sent again with the same nonce."
		d.State, d.LastError = "pending", cause
		if pin, ok := s.discord[eventID]; ok {
			pin.State, pin.LastError, pin.Resend, pin.UpdatedAt = "pending", cause, true, nowText()
		}
		s.log.Info("alerts discord notification held for a re-send", "module", "alerts", "event_id", eventID)
		n++
	}
	return n
}

// SettleDiscordResend ends a held re-send whose pinned channel is no longer the
// configured one: the nonce only deduplicates within its channel, so the notice
// is not sent anywhere else. It reports whether eventID was such a re-send.
func (s *Store) SettleDiscordResend(ctx context.Context, eventID string, kind seam.AlertEventKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	pin, ok := s.discord[eventID]
	if !ok || !pin.Resend || pin.State != "pending" {
		return false
	}
	cause := "Gormlin stopped while the Discord notification was being created, and the Discord channel it was pinned to is no longer the configured one; it was not sent again."
	if err := s.appendDeliveryLine(deliveryLine{EventID: eventID, EventKind: kind, Channel: seam.AlertDiscord, State: "interrupted", Cause: cause, At: time.Now().UTC()}); err != nil {
		return true
	}
	pin.State, pin.LastError, pin.Resend, pin.UpdatedAt = "interrupted", cause, false, nowText()
	if d, ok := s.deliveries[deliveryKey(eventID, seam.AlertDiscord)]; ok {
		d.State, d.LastError = "interrupted", cause
		d.Attempts++
	}
	return true
}

// DiscordNotificationIsResend reports whether the event's notification is held
// for a re-send after a restart.
func (s *Store) DiscordNotificationIsResend(ctx context.Context, eventID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	pin, ok := s.discord[eventID]
	return ok && pin.Resend
}
