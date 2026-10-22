//go:build !windows && !(darwin && cgo)

package alerts

import (
	"fmt"
	"log/slog"
)

// ProtocolRegistration is the shape a Windows host fills in. Elsewhere it stays
// empty and the caller reports the capability unsupported.
type ProtocolRegistration struct {
	Key     string
	Command string
	Changed bool
}

// RegisterActivationProtocol is unsupported off Windows. The OS notification
// activation this protocol exists to receive has no source here, so the refusal
// is typed rather than a silent no-op that would read as a successful register.
func RegisterActivationProtocol(executablePath, dataRoot string, log *slog.Logger) (ProtocolRegistration, error) {
	if log == nil {
		log = slog.Default()
	}
	log.Info("alerts activation protocol unsupported", "module", "alerts", "receipt", true,
		"protocol", ToastActivationScheme)
	return ProtocolRegistration{}, fmt.Errorf("alerts: this host registers no %s protocol handler", ToastActivationScheme)
}
