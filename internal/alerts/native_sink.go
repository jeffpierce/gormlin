package alerts

import (
	"log/slog"
	"runtime"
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
	mu       sync.Mutex
	receive  func(string)
	held     []string
	draining bool
	log      *slog.Logger
}

// SetNativeActivationReceiver names where an in-process notification click is
// routed. The receiver gets the same gormlin://alert/open URI a Windows toast
// carries, so both platforms resolve through Authority.Activate. Clicks held
// before a receiver existed are handed over now, oldest first.
func SetNativeActivationReceiver(receive func(uri string)) {
	nativeActivation.mu.Lock()
	nativeActivation.receive = receive
	start := receive != nil && len(nativeActivation.held) > 0 && !nativeActivation.draining
	if start {
		nativeActivation.draining = true
	}
	nativeActivation.mu.Unlock()
	if start {
		drainNativeActivations()
	}
}

func nativeNotificationReceiver() string {
	if runtime.GOOS == "linux" {
		return "linux-notification-action"
	}
	return macNotificationDelegateReceiver
}

func deliverNativeActivation(uri string, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	if !IsActivationURI(uri) {
		log.Warn("alerts notification activation rejected", "module", "alerts", "receipt", true,
			"effect", "the notification click was ignored", "uri_bytes", len(uri), "cause", "not_a_gormlin_activation")
		return
	}
	nativeActivation.mu.Lock()
	if len(nativeActivation.held) >= heldNativeActivationLimit {
		nativeActivation.held = nativeActivation.held[1:]
		log.Warn("alerts notification activation dropped", "module", "alerts", "receipt", true,
			"effect", "oldest_pending_click_dropped", "cause", "activation_queue_full")
	}
	nativeActivation.held = append(nativeActivation.held, uri)
	nativeActivation.log = log
	start := nativeActivation.receive != nil && !nativeActivation.draining
	if start {
		nativeActivation.draining = true
	}
	nativeActivation.mu.Unlock()
	if start {
		drainNativeActivations()
	}
}

// The same FIFO drains held and newly arrived callbacks. Calling the consumer
// outside the mutex permits receiver rebinding without reentrant deadlocks.
func drainNativeActivations() {
	for {
		nativeActivation.mu.Lock()
		if nativeActivation.receive == nil || len(nativeActivation.held) == 0 {
			nativeActivation.draining = false
			nativeActivation.mu.Unlock()
			return
		}
		receive, uri, log := nativeActivation.receive, nativeActivation.held[0], nativeActivation.log
		nativeActivation.held = nativeActivation.held[1:]
		nativeActivation.mu.Unlock()
		if log != nil {
			log.Info("alerts native activation delivered", "module", "alerts", "receipt", true,
				"activation_receiver", nativeNotificationReceiver(), "uri_bytes", len(uri))
		}
		receive(uri)
	}
}
