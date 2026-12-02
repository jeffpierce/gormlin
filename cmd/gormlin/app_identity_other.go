//go:build !windows

package main

import "log/slog"

// Package identity and AppUserModelID are Windows taskbar concepts
// (app_identity_windows.go); other platforms have nothing to read or set.
func applyProcessAppIdentity() {}

func reportAppIdentity(logger *slog.Logger) {}
