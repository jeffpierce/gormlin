package defaultbrowser

import (
	"log/slog"
	"sync"
)

// Open sources, named in receipts so a diagnosis can tell which door a target
// came through.
const (
	SourceArgv       = "argv"
	SourceForwarded  = "forwarded_by_second_launch"
	SourceAppleEvent = "apple_event_url"
	SourceAppleOpen  = "apple_event_open_document"
)

// pendingNativeLimit bounds targets that arrive before a receiver is set. The
// operating system delivers a cold-launch URL as soon as the process exists,
// before the host has composed anything that could open it.
const pendingNativeLimit = 8

var native struct {
	mu      sync.Mutex
	fn      func(source, raw string)
	pending [][2]string
}

// SetNativeReceiver installs the consumer of targets the OS delivers inside this
// process (macOS Apple events) and releases any that arrived earlier, in order.
func SetNativeReceiver(fn func(source, raw string)) {
	native.mu.Lock()
	native.fn = fn
	held := native.pending
	if fn != nil {
		native.pending = nil
	}
	native.mu.Unlock()
	if fn == nil {
		return
	}
	for _, item := range held {
		fn(item[0], item[1])
	}
}

// deliverNative hands one OS-delivered target to the receiver, or holds it.
func deliverNative(source, raw string) {
	native.mu.Lock()
	fn := native.fn
	if fn == nil {
		if len(native.pending) >= pendingNativeLimit {
			native.mu.Unlock()
			slog.Warn("url_open_refused", "module", "browser", "receipt", true, "source", source, "cause", "native_pending_queue_full", "effect", "new_target_not_queued", "queue_capacity", pendingNativeLimit)
			return
		}
		native.pending = append(native.pending, [2]string{source, raw})
	}
	native.mu.Unlock()
	if fn != nil {
		fn(source, raw)
	}
}
