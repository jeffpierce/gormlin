//go:build windows

package alerts

import (
	"fmt"
	"log/slog"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// protocolKey is the per-user protocol handler key. HKCU needs no elevation, so
// startup never asks for admin to make its own notifications clickable.
const protocolKey = `Software\Classes\` + ToastActivationScheme

// ProtocolRegistration is what startup actually wrote, for the boot receipt.
type ProtocolRegistration struct {
	Key     string
	Command string
	// Changed is false when the registry already held exactly this command, so
	// an idempotent startup is visible as such instead of looking like a write.
	Changed bool
}

// RegisterActivationProtocol points the gormlin: protocol at this executable.
//
// The command embeds the data root because the activation route is per-root: a
// forwarded activation must reach the host that owns the ledger the event lives
// in, and the launching process learns which root that is only from here. `%1`
// is quoted so a path with spaces stays one argument.
//
// The write is idempotent: the existing command is read first and left alone
// when it already matches, so a normal boot does not churn the registry. It
// carries no credential and no event identity - only this host's own executable
// path and data root.
func RegisterActivationProtocol(executablePath, dataRoot string, log *slog.Logger) (ProtocolRegistration, error) {
	if log == nil {
		log = slog.Default()
	}
	if strings.TrimSpace(executablePath) == "" {
		return ProtocolRegistration{}, fmt.Errorf("alerts: protocol registration needs this host's executable path")
	}
	command := `"` + executablePath + `"`
	if root := strings.TrimSpace(dataRoot); root != "" {
		command += ` --data-root "` + root + `"`
	}
	command += ` "%1"`
	out := ProtocolRegistration{Key: `HKCU\` + protocolKey, Command: command}

	root, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return out, fmt.Errorf("alerts: open %s: %w", out.Key, err)
	}
	defer root.Close()
	// "URL:..." in the default value and a present (empty) "URL Protocol" value
	// are what make the shell treat this key as a protocol handler.
	if err = root.SetStringValue("", "URL:Gormlin alert activation"); err != nil {
		return out, fmt.Errorf("alerts: describe %s: %w", out.Key, err)
	}
	if err = root.SetStringValue("URL Protocol", ""); err != nil {
		return out, fmt.Errorf("alerts: mark %s as a protocol: %w", out.Key, err)
	}

	commandKey, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey+`\shell\open\command`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return out, fmt.Errorf("alerts: open %s\\shell\\open\\command: %w", out.Key, err)
	}
	defer commandKey.Close()
	existing, _, readErr := commandKey.GetStringValue("")
	if readErr == nil && existing == command {
		log.Info("alerts activation protocol registered", "module", "alerts", "receipt", true,
			"protocol", ToastActivationScheme, "key", out.Key, "command", command, "changed", false)
		return out, nil
	}
	if err = commandKey.SetStringValue("", command); err != nil {
		return out, fmt.Errorf("alerts: write %s\\shell\\open\\command: %w", out.Key, err)
	}
	out.Changed = true
	log.Info("alerts activation protocol registered", "module", "alerts", "receipt", true,
		"protocol", ToastActivationScheme, "key", out.Key, "command", command, "changed", true,
		"previous_present", readErr == nil)
	return out, nil
}
