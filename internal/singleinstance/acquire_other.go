//go:build !windows && !darwin && !linux

package singleinstance

import (
	"log/slog"
	"time"
)

// Acquire on a non-Windows host establishes no ownership and claims none.
//
// The single-instance rule exists to route a Windows OS activation to the
// running host. Without that activation source there is nothing to route, so
// this returns RoleUnsupported: the process runs normally, and every receipt
// says plainly that no ownership was established rather than reporting a
// primary this host never claimed.
func Acquire(dataRoot string, log *slog.Logger) (*Holder, error) {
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
