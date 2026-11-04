package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ToastSender interface {
	Available() bool
	Send(context.Context, ToastNotice) error
}

type ToastDelivery struct {
	store  *Store
	sender ToastSender
	log    *slog.Logger
	stop   chan struct{}
	done   chan struct{}
	// sinkUp is the last observed sender availability (loop goroutine only):
	// a change is logged once, not every tick.
	sinkUp  bool
	sinkSet bool
}

func NewToastDelivery(store *Store, sender ToastSender, log *slog.Logger) *ToastDelivery {
	if log == nil {
		log = slog.Default()
	}
	return &ToastDelivery{store: store, sender: sender, log: log, stop: make(chan struct{}), done: make(chan struct{})}
}
func (d *ToastDelivery) Start(ctx context.Context) error {
	if d == nil {
		return fmt.Errorf("alerts: native toast sink unavailable")
	}
	if d.store == nil || d.sender == nil {
		close(d.done)
		return fmt.Errorf("alerts: native toast sink unavailable")
	}
	// A sink the operator can switch on later (macOS permission) still runs
	// its loop; each tick checks availability and names skipped events.
	if !d.sender.Available() && !sinkSupported(d.sender) {
		close(d.done)
		if reason := sinkReason(d.sender); reason != "" {
			return fmt.Errorf("alerts: native toast sink unavailable: %s", reason)
		}
		return fmt.Errorf("alerts: native toast sink unavailable")
	}
	if err := d.store.PrimeDelivery(ctx); err != nil {
		return err
	}
	go d.loop(ctx)
	return nil
}
func (d *ToastDelivery) Close() {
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
func (d *ToastDelivery) loop(ctx context.Context) {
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

// sinkState reports whether the native sink can deliver now and why not,
// logging only when that changes: WARN going down, INFO coming back.
func (d *ToastDelivery) sinkState() (bool, string) {
	up := d.sender.Available()
	reason := sinkReason(d.sender)
	if !d.sinkSet || up != d.sinkUp {
		if up {
			d.log.Info("alerts toast sink available", "module", "alerts", "receipt", true, "reason", reason)
		} else {
			d.log.Info("alerts toast sink unavailable", "module", "alerts", "receipt", true, "reason", reason, "effect", "OS toasts are not sent; in-app alerts still deliver")
		}
		d.sinkUp, d.sinkSet = up, true
	}
	if !up && reason == "" {
		reason = "The native OS notification sink is unavailable."
	}
	return up, reason
}

func (d *ToastDelivery) deliver(ctx context.Context) {
	d.sinkState()
	events, err := d.store.Events(ctx)
	if err != nil {
		d.log.Warn("alerts toast read failed", "effect", "toasts skipped this pass", "error_type", "event_projection", "error", err.Error())
		return
	}
	for _, event := range events {
		if !toastSends(event.EventKind) {
			continue
		}
		state, found, stateErr := d.store.DeliveryState(ctx, event.ID, seam.AlertOSToast)
		if stateErr != nil {
			d.log.Warn("alerts toast state failed", "effect", "this toast was skipped this pass", "event_id", event.ID, "error", stateErr.Error())
			continue
		}
		if found && state == "delivered" {
			continue
		}
		if found && state == "skipped_startup" {
			continue
		}
		if found && state == "skipped_disabled" {
			continue
		}
		enabled, prefErr := d.store.PreferenceEnabled(ctx, event.EventKind, seam.AlertOSToast)
		if prefErr != nil {
			d.log.Warn("alerts toast preference failed", "effect", "this toast was skipped this pass", "event_id", event.ID, "error", prefErr.Error())
			continue
		}
		if !enabled {
			_ = d.store.RecordDelivery(ctx, event, seam.AlertOSToast, "skipped_disabled", "")
			continue
		}
		if up, reason := d.sinkState(); !up {
			// Recorded so the event is not toasted late, after the operator
			// re-enables notifications; the cause travels with the record.
			_ = d.store.RecordDelivery(ctx, event, seam.AlertOSToast, "skipped_disabled", reason)
			d.log.Info("alerts toast not delivered", "module", "alerts", "receipt", true, "effect", "recorded as skipped; in-app alert still shows",
				"event_id", event.ID, "event_kind", event.EventKind, "hold_id", event.HoldID,
				"operation_id", event.OperationID, "error_type", "native_sink_unavailable", "reason", reason)
			continue
		}
		title, body := toastText(event)
		notice := ToastNotice{Title: title, Body: body, Event: event}
		sendErr := d.sender.Send(ctx, notice)
		if sendErr != nil {
			_ = d.store.RecordDelivery(ctx, event, seam.AlertOSToast, "failed", sendErr.Error())
			d.log.Warn("alerts toast failed", "effect", "this toast was not shown; in-app alert still shows", "event_id", event.ID, "event_kind", event.EventKind,
				"toast_tag", ToastTag(event.ID), "error_type", "native_sink", "error", sendErr.Error())
			continue
		}
		// The receipt names the identity the toast actually carries, so a later
		// activation can be matched against what was delivered.
		d.log.Debug("alerts toast delivered", "module", "alerts", "receipt", true,
			"event_id", event.ID, "event_kind", event.EventKind, "hold_id", event.HoldID,
			"hold_generation", event.HoldGeneration, "toast_tag", ToastTag(event.ID),
			"toast_group", ToastGroup, "activation_identity_bytes", len(ToastLaunchArgument(event)),
			"activation_receiver", toastActivationReceiver(d.sender))
		if recordErr := d.store.RecordDelivery(ctx, event, seam.AlertOSToast, "delivered", ""); recordErr != nil {
			d.log.Warn("alerts toast receipt failed", "event_id", event.ID, "error", recordErr.Error())
		}
	}
}
func toastText(event seam.AlertEvent) (string, string) {
	if event.EventKind == seam.AlertTaskHolding {
		switch event.Reason {
		case "blocked_by_failed_tasks":
			return "Gormlin needs a ruling", "A run is stuck on failed tasks. Open the Board to retry or stop it."
		case "admission_held":
			return "Gormlin needs a ruling", "A run is waiting to start a task. Open the Board to see why."
		case "worker_question":
			return "Gormlin needs a ruling", "A worker is waiting for your answer. Open the Board to reply."
		}
		return "Gormlin needs a ruling", "A task is parked on a hold. Open Gormlin to review the saved evidence."
	}
	if event.EventKind == seam.AlertAgentNotify {
		return event.Title, event.Reason
	}
	if event.EventKind == seam.AlertSessionBudget {
		return "Session token budget warning", event.Reason
	}
	return "Provider ceiling reached", "A provider lane reached its configured request ceiling. New dispatch is held."
}

var _ = (*ToastDelivery)(nil)

// toastSends names the event kinds the OS toast channel notifies.
func toastSends(kind seam.AlertEventKind) bool {
	return kind == seam.AlertTaskHolding || kind == seam.AlertCeilingReached || kind == seam.AlertSessionBudget || kind == seam.AlertAgentNotify
}
