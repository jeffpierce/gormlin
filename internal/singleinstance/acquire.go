package singleinstance

import "log/slog"

// Acquire claims the data for a windowed host and accepts its activations.
func Acquire(root string, log *slog.Logger) (*Holder, error) {
	return acquire(root, log, true)
}

// AcquireWriter uses the same exclusive claim without promising a window.
// Its listener refuses activations rather than acknowledging undeliverable work.
func AcquireWriter(root string, log *slog.Logger) (*Holder, error) {
	return acquire(root, log, false)
}

func activationQueue(window bool) chan string {
	if !window {
		return nil
	}
	return make(chan string, activationBuffer)
}
