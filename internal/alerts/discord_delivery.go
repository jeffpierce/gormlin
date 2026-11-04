package alerts

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type DiscordNoticeSender interface {
	AlertDestination(context.Context) (seam.DiscordDestination, bool, bool, int64, error)
	SendAlert(context.Context, seam.DiscordDestination, seam.AlertEvent) (state, remoteID, cause string, retryAfter time.Duration)
}

type DiscordDelivery struct {
	store  *Store
	sender DiscordNoticeSender
	log    *slog.Logger
	stop   chan struct{}
	done   chan struct{}
}

func NewDiscordDelivery(store *Store, sender DiscordNoticeSender, log *slog.Logger) *DiscordDelivery {
	if log == nil {
		log = slog.Default()
	}
	return &DiscordDelivery{store: store, sender: sender, log: log, stop: make(chan struct{}), done: make(chan struct{})}
}

func (d *DiscordDelivery) Start(ctx context.Context) error {
	if d == nil {
		return errors.New("alerts: Discord notification sink unavailable")
	}
	if d.store == nil || d.sender == nil {
		close(d.done)
		return errors.New("alerts: Discord notification sink unavailable")
	}
	if err := d.store.PrimeChannelDelivery(ctx, seam.AlertDiscord); err != nil {
		close(d.done)
		return err
	}
	if err := d.store.RecoverDiscordNotificationAttempts(ctx); err != nil {
		close(d.done)
		return err
	}
	go d.loop(ctx)
	return nil
}

func (d *DiscordDelivery) Close() {
	if d == nil {
		return
	}
	select {
	case <-d.stop:
	default:
		close(d.stop)
	}
	select {
	case <-d.done:
	case <-time.After(2 * time.Second):
	}
}

func (d *DiscordDelivery) loop(ctx context.Context) {
	defer close(d.done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	d.deliver(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.stop:
			return
		case <-ticker.C:
			d.deliver(ctx)
		}
	}
}

func (d *DiscordDelivery) deliver(ctx context.Context) {
	events, err := d.store.Events(ctx)
	if err != nil {
		d.log.Warn("alerts Discord event read failed", "module", "alerts", "effect", "Discord delivery skipped this pass", "error", err.Error())
		return
	}
	for _, event := range events {
		d.deliverEvent(ctx, event)
	}
}

func (d *DiscordDelivery) deliverEvent(ctx context.Context, event seam.AlertEvent) {
	state, found, err := d.store.DeliveryState(ctx, event.ID, seam.AlertDiscord)
	if err != nil || (found && terminalAlertState(state)) {
		return
	}
	if found && (state == "pending" || state == "sending") && !d.store.DiscordNotificationCanAttempt(ctx, event.ID) {
		return
	}
	enabled, err := d.store.PreferenceEnabled(ctx, event.EventKind, seam.AlertDiscord)
	if err != nil {
		d.log.Warn("alerts Discord preference read failed", "module", "alerts", "event_id", event.ID, "effect", "this event is not sent to Discord this pass", "error", err.Error())
		return
	}
	if !enabled {
		_ = d.store.RecordDelivery(ctx, event, seam.AlertDiscord, "skipped_disabled", "")
		_ = d.store.MarkDiscordNotification(ctx, event.ID, seam.DiscordDestination{}, "skipped_disabled", "")
		return
	}
	if !found {
		if err = d.store.RecordDelivery(ctx, event, seam.AlertDiscord, "pending", ""); err != nil {
			return
		}
	}
	destination, configured, ready, credentialGeneration, err := d.sender.AlertDestination(ctx)
	if err != nil {
		d.notePending(ctx, event, err.Error())
		return
	}
	if !configured || !validAlertDestination(destination) {
		if found && state == "pending" {
			return
		}
		_ = d.store.RecordDelivery(ctx, event, seam.AlertDiscord, "skipped_disabled", "")
		_ = d.store.MarkDiscordNotification(ctx, event.ID, seam.DiscordDestination{}, "skipped_disabled", "Discord integration is not enabled with a complete destination.")
		return
	}
	pinned, err := d.store.PinDiscordNotification(ctx, event.ID, destination)
	if err != nil {
		d.notePending(ctx, event, err.Error())
		return
	}
	if !sameAlertDestination(pinned, destination) {
		if d.store.SettleDiscordResend(ctx, event.ID, event.EventKind) {
			return
		}
		d.log.Info("alerts Discord destination changed; retained receipt was not redirected", "module", "alerts", "receipt", true, "event_id", event.ID, "effect", "the receipt stays with the destination it was pinned to")
		return
	}
	if pinned.BotID == "" {
		d.notePending(ctx, event, "Authenticated Discord bot identity has not been observed for this pinned configuration.")
		return
	}
	if !ready {
		d.notePending(ctx, event, "The pinned Discord destination is waiting for its authenticated Gateway session.")
		return
	}
	attemptID := seam.NewOpaqueID()
	if err = d.store.BeginDiscordNotificationAttempt(ctx, event.ID, event.EventKind, pinned, attemptID, credentialGeneration); err != nil {
		d.log.Warn("alerts Discord attempt receipt could not be saved", "module", "alerts", "event_id", event.ID, "effect", "this Discord delivery attempt was not made and will be retried", "error", err.Error())
		return
	}
	result, remoteID, cause, retryAfter := d.sender.SendAlert(ctx, pinned, event)
	if result != "delivered" && result != "pending" && result != "failed" && result != "interrupted" {
		raw := result
		if len(raw) > 64 {
			raw = raw[:64]
		}
		result, cause = "interrupted", "Discord sender returned an outcome outside the delivery set: "+raw
	}
	if err = d.store.FinishDiscordNotificationAttempt(ctx, event.ID, event.EventKind, attemptID, result, remoteID, cause, retryAfter); err != nil {
		d.log.Error("alerts Discord result receipt could not be saved", "module", "alerts", "event_id", event.ID, "effect", "the delivery outcome is not recorded and may be sent again", "error", err.Error())
	}
}

func (d *DiscordDelivery) notePending(ctx context.Context, event seam.AlertEvent, cause string) {
	// A held re-send writes no pending line: its last line stays sending, so a
	// stop before the re-send is still known to have had a create in flight.
	if !d.store.DiscordNotificationIsResend(ctx, event.ID) {
		_ = d.store.RecordDelivery(ctx, event, seam.AlertDiscord, "pending", cause)
	}
	_ = d.store.NoteDiscordNotification(ctx, event.ID, cause)
}

func terminalAlertState(state string) bool {
	return state == "delivered" || state == "failed" || state == "interrupted" || state == "skipped_startup" || state == "skipped_disabled"
}

func validAlertDestination(d seam.DiscordDestination) bool {
	return d.IntegrationID != "" && d.OperatorID != "" && d.DMChannelID != "" && d.BindingRev > 0 && d.ConfigRev > 0
}

func sameAlertDestination(a, b seam.DiscordDestination) bool {
	return a.IntegrationID == b.IntegrationID && (a.BotID == "" || b.BotID == "" || a.BotID == b.BotID) &&
		a.OperatorID == b.OperatorID && a.DMChannelID == b.DMChannelID && a.BindingRev == b.BindingRev && a.ConfigRev == b.ConfigRev
}
