//go:build !windows && !darwin && !linux

package singleinstance

import (
	"log/slog"
	"time"
)

// Unsupported platforms report no ownership; write-capable boot refuses to
// proceed rather than opening shared state without a process claim.
func acquire(dataRoot string, log *slog.Logger, window bool) (*Holder, error) {
	if log == nil {
		log = slog.Default()
	}
	holder := &Holder{names: NamesFor(dataRoot), role: RoleUnsupported, log: log}
	log.Info("single instance unsupported", holder.Receipt()...)
	return holder, nil
}

// Forward is unsupported here; the caller reports that rather than exiting as
// though an activation had been delivered.
func Forward(dataRoot, payload string, timeout time.Duration, log *slog.Logger) error {
	return ErrUnsupported
}
