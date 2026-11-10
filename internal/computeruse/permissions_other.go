//go:build !darwin || !cgo

package computeruse

import "log/slog"

// RequestOSPermissions does nothing here: only macOS gates computer use behind per-app grants.
func RequestOSPermissions(*slog.Logger) {}
