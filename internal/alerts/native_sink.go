package alerts

import (
	"log/slog"
	"sync"
)

// Native toast and badge senders may also report, in operator words, why they
// cannot deliver right now (Reason), and whether this host has the sink at all
// (Supported). A sender without Supported is assumed to have one: the Windows
// taskbar sink becomes Available only after its window registers, but it is
// never absent. The macOS sink can turn on and off while Gormlin runs, because
// the operator owns its permission in System Settings.
type nativeSinkReason interface{ Reason() string }
type nativeSinkSupport interface{ Supported() bool }

func sinkSupported(sender any) bool {
	if sender == nil {
		return false
	}
	if support, ok := sender.(nativeSinkSupport); ok {
		return support.Supported()
	}
	return true
}

func sinkReason(sender any) string {
	if reason, ok := sender.(nativeSinkReason); ok {
		return reason.Reason()
	}
	return ""
}

// Optional sender verbs. Degraded: the sink accepts notices but the operator's
// OS settings keep them from showing normally (macOS alert style None), so the
// Alerts surface explains it even though the channel is on. ActivationReceiver:
// how a click on this sender's notice comes back, named in delivery receipts.
type nativeSinkDegraded interface{ Degraded() bool }
type nativeSinkActivation interface{ ActivationReceiver() string }

func sinkDegraded(sender any) bool {
	if degraded, ok := sender.(nativeSinkDegraded); ok {
		return degraded.Degraded()
	}
	return false
}

func toastActivationReceiver(sender any) string {
	if receiver, ok := sender.(nativeSinkActivation); ok {
		return receiver.ActivationReceiver()
	}
	return ToastActivationScheme + "-protocol"
}

// macNotificationDelegateReceiver names the UNUserNotificationCenter delegate
// route a macOS notification click takes back into this process.
const macNotificationDelegateReceiver = "macos-notification-delegate"

// heldNativeActivationLimit bounds clicks that arrive before a receiver is
// registered (a click that cold-launched Gormlin reaches the delegate at
// launch, before boot binds the activation relay).
const heldNativeActivationLimit = 8

var nativeActivation struct {
	mu      sync.Mutex
	receive func(string)
	held    []string
	log     *slog.Logger
}

// SetNativeActivationReceiver names where an in-process notification click is
// routed. The receiver gets the same gormlin://alert/open URI a Windows toast
// carries, so both platforms resolve through Authority.Activate. Clicks held
// before a receiver existed are handed over now, oldest first.
func SetNativeActivationReceiver(receive func(uri string)) {
	nativeActivation.mu.Lock()
	nativeActivation.receive = receive
	var held []string
	if receive != nil {
		held, nativeActivation.held = nativeActivation.held, nil
	}
	log := nativeActivation.log
	nativeActivation.mu.Unlock()
	if len(held) == 0 {
		return
	}
	if log == nil {
		log = slog.Default()
	}
	log.Info("alerts notification activations released", "module", "alerts", "receipt", true,
		"held", len(held), "activation_receiver", macNotificationDelegateReceiver)
	for _, uri := range held {
		receive(uri)
	}
}

func deliverNativeActivation(uri string, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	if !IsActivationURI(uri) {
		log.Warn("alerts notification activation rejected", "module", "alerts", "receipt", true,
			"effect", "the notification click was ignored",
			"uri_bytes", len(uri), "error_type", "activation_identity",
			"cause", "the clicked notification carried no Gormlin alert identity")
		return
	}
	nativeActivation.mu.Lock()
	receive := nativeActivation.receive
	if receive == nil {
		dropped := 0
		if len(nativeActivation.held) >= heldNativeActivationLimit {
			dropped = len(nativeActivation.held[0])
			nativeActivation.held = nativeActivation.held[1:]
		}
		nativeActivation.held = append(nativeActivation.held, uri)
		nativeActivation.log = log
		held := len(nativeActivation.held)
		nativeActivation.mu.Unlock()
		if dropped > 0 {
			log.Warn("alerts notification activation dropped", "module", "alerts", "receipt", true,
				"effect", "the oldest notification clicks were discarded",
				"dropped_bytes", dropped, "held", held, "cause", "held activation queue full before a receiver registered")
		}
		log.Info("alerts notification activation held", "module", "alerts", "receipt", true,
			"uri_bytes", len(uri), "held", held, "cause", "no activation receiver is registered yet")
		return
	}
	nativeActivation.mu.Unlock()
	log.Info("alerts notification activated", "module", "alerts", "receipt", true,
		"uri_bytes", len(uri), "activation_receiver", macNotificationDelegateReceiver)
	receive(uri)
}
