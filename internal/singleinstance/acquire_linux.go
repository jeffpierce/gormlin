//go:build linux

package singleinstance

import "log/slog"

func Acquire(dataRoot string, log *slog.Logger) (*Holder, error) {
	return acquireUnix(dataRoot, log)
}
