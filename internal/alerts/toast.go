package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// deliveryGap is the least time between two delivery passes that changes
// started: a burst of alert-view changes is read once at its end.
const deliveryGap = 250 * time.Millisecond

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
	// started is set once Start has begun priming: Close waits for the loop only
	// then, so a delivery that was never started does not hold shutdown for 2 s.
	started atomic.Bool
	// sinkUp is the last observed sender availability (loop goroutine only):
	// a change is logged once, not every tick.
	sinkUp  bool
	sinkSet bool
	// laneName names a ceiling's lane in its toast (SetLaneNames).
	laneName func(context.Context, seam.RequestLimitScope) string
	// ceilingToasts maps a ceiling stop's key to the event whose toast reported
	// it (loop goroutine only).
	ceilingToasts map[string]string
}

func NewToastDelivery(store *Store, sender ToastSender, log *slog.Logger) *ToastDelivery {
	if log == nil {
		log = slog.Default()
	}
	return &ToastDelivery{store: store, sender: sender, log: log, stop: make(chan struct{}), done: make(chan struct{}), ceilingToasts: map[string]string{}}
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
	d.started.Store(true)
	if err := d.store.PrimeDelivery(ctx); err != nil {
		close(d.done)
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
	if d.started.Load() {
		select {
		case <-d.done:
		case <-time.After(2 * time.Second):
		}
	}
	if closer, ok := d.sender.(interface{ Close() }); ok {
		closer.Close()
	}
}

// loop delivers once at start and then each time the alert view may have
// changed (Store.Subscribe); nothing runs while the view stands still.
func (d *ToastDelivery) loop(ctx context.Context) {
	defer close(d.done)
	changes := d.store.Subscribe()
	defer changes.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-d.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	d.log.Info("alerts toast delivery started", "module", "alerts", "receipt", true, "wakes_on", "alert view change")
	statewatch.Loop{Wake: changes.C(), Gap: deliveryGap, Pass: func(time.Time) time.Time {
		d.deliver(ctx)
		return time.Time{}
	}}.Run(ctx)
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
		d.log.Warn("alerts toast read failed", "module", "alerts", "effect", "toasts skipped this pass", "error_type", "event_projection", "error", err.Error())
		return
	}
	for _, event := range events {
		// Every kind is delivered by its switch: a kind whose switch is off is
		// recorded as skipped below, never silently passed over.
		state, found, stateErr := d.store.DeliveryState(ctx, event.ID, seam.AlertOSToast)
		if stateErr != nil {
			d.log.Warn("alerts toast state failed", "module", "alerts", "effect", "this toast was skipped this pass", "event_id", event.ID, "error", stateErr.Error())
			continue
		}
		if found && toastSettled(state) {
			continue
		}
		enabled, prefErr := d.store.PreferenceEnabled(ctx, event.EventKind, seam.AlertOSToast)
		if prefErr != nil {
			d.log.Warn("alerts toast preference failed", "module", "alerts", "effect", "this toast was skipped this pass", "event_id", event.ID, "error", prefErr.Error())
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
		stop, isStop := d.store.ceilingStop(event.ID)
		if first, reported := d.ceilingToasts[stop.key()]; isStop && reported {
			_ = d.store.RecordDelivery(ctx, event, seam.AlertOSToast, toastSameCeiling, "")
			d.log.Info("alerts ceiling toast not repeated", "module", "alerts", "receipt", true, "event_id", event.ID,
				"policy_park", event.PolicyParkID, "measure", stop.Measure, "policy_id", stop.PolicyID,
				"reported_by_event", first, "cause", "an earlier toast reported this ceiling stop; the in-app alert still shows")
			continue
		}
		title, body := d.toastText(ctx, event)
		notice := ToastNotice{Title: title, Body: body, Event: event}
		if d.store.homes != nil && d.store.homes.Files != nil {
			notice.ProfileRoot = d.store.homes.Files.Root()
		}
		if len(notice.LaunchArgument()) > maxToastLaunchBytes {
			d.log.Error("alerts toast identity exceeds platform bound", "module", "alerts", "event_id", event.ID, "effect", "toast_not_sent_in_app_alert_retained")
			continue
		}
		sendErr := d.sender.Send(ctx, notice)
		if sendErr != nil {
			_ = d.store.RecordDelivery(ctx, event, seam.AlertOSToast, "failed", sendErr.Error())
			d.log.Warn("alerts toast failed", "module", "alerts", "effect", "this toast was not shown; in-app alert still shows", "event_id", event.ID, "event_kind", event.EventKind,
				"toast_tag", notice.Tag(), "error_type", "native_sink", "error", sendErr.Error())
			continue
		}
		// The receipt names the identity the toast actually carries, so a later
		// activation can be matched against what was delivered.
		d.log.Debug("alerts toast delivered", "module", "alerts", "receipt", true,
			"event_id", event.ID, "event_kind", event.EventKind, "hold_id", event.HoldID,
			"hold_generation", event.HoldGeneration, "toast_tag", notice.Tag(),
			"toast_group", ToastGroup, "activation_identity_bytes", len(notice.LaunchArgument()),
			"activation_receiver", toastActivationReceiver(d.sender))
		if isStop {
			d.ceilingToasts[stop.key()] = event.ID
		}
		if recordErr := d.store.RecordDelivery(ctx, event, seam.AlertOSToast, "delivered", ""); recordErr != nil {
			d.log.Warn("alerts toast receipt failed", "module", "alerts", "event_id", event.ID, "error", recordErr.Error())
		}
	}
}

var _ = (*ToastDelivery)(nil)
