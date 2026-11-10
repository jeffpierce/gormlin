//go:build !darwin || !cgo

package computeruse

import "log/slog"

// OSPermissions reports every permission as held: only macOS gates computer use behind
// per-app grants.
func OSPermissions() int { return permAll }

// RequestOSPermissions does nothing here, for the same reason.
func RequestOSPermissions(*slog.Logger) {}
