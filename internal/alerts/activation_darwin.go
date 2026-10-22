//go:build darwin && cgo

package alerts

import "log/slog"

// ProtocolRegistration names how this host receives notification clicks.
type ProtocolRegistration struct {
	Key     string
	Command string
	Changed bool
}

// RegisterActivationProtocol registers nothing on macOS: a notification click
// is handed to this running process by UNUserNotificationCenter's delegate
// (notify_mac_darwin.m) and routed through SetNativeActivationReceiver. The
// receipt names that receiver instead of reporting a missing protocol.
func RegisterActivationProtocol(executablePath, dataRoot string, log *slog.Logger) (ProtocolRegistration, error) {
	if log == nil {
		log = slog.Default()
	}
	log.Info("alerts activation receiver", "module", "alerts", "receipt", true,
		"receiver", "macos-notification-delegate", "protocol_registered", false)
	return ProtocolRegistration{Key: "macos-notification-delegate"}, nil
}
