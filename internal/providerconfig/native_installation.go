package providerconfig

import (
	"fmt"
	"path/filepath"
	"strings"
)

// NativeInstallation identifies an installation, not the version resolved for a
// particular process. Entrypoints may be stable wrappers or application bundles.
type NativeInstallation struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

const (
	InstallationCodexDesktop = "codex-desktop"
	InstallationEntrypoint   = "entrypoint"
)

// ProcessSettings has one authoritative wire shape: the selected installation.
type ProcessSettings struct {
	SchemaVersion      int                 `json:"schema_version"`
	Installation       *NativeInstallation `json:"installation,omitempty"`
	ProtocolContractID string              `json:"protocol_contract_id,omitempty"`
}

// CodexInstallationForPath upgrades a legacy path without accessing the machine.
// The desktop updater owns bin/<version>/codex.exe; the stable locator is bin.
func CodexInstallationForPath(path string) NativeInstallation {
	path = filepath.Clean(strings.TrimSpace(path))
	if strings.EqualFold(filepath.Base(path), "bin") &&
		strings.EqualFold(filepath.Base(filepath.Dir(path)), "Codex") &&
		strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(path))), "OpenAI") {
		return NativeInstallation{Kind: InstallationCodexDesktop, Path: path}
	}
	version := filepath.Dir(path)
	bin := filepath.Dir(version)
	codex := filepath.Dir(bin)
	if strings.EqualFold(filepath.Base(path), "codex.exe") &&
		strings.EqualFold(filepath.Base(bin), "bin") &&
		strings.EqualFold(filepath.Base(codex), "Codex") &&
		strings.EqualFold(filepath.Base(filepath.Dir(codex)), "OpenAI") {
		return NativeInstallation{Kind: InstallationCodexDesktop, Path: bin}
	}
	return NativeInstallation{Kind: InstallationEntrypoint, Path: path}
}

func (i NativeInstallation) Validate() error {
	if i.Kind != InstallationCodexDesktop && i.Kind != InstallationEntrypoint {
		return fmt.Errorf("unknown native installation kind")
	}
	if err := boundedDisplayText(i.Path, "installation.path", 2048); err != nil {
		return err
	}
	if strings.ContainsAny(i.Path, "{}%$") {
		return fmt.Errorf("installation path must be literal")
	}
	return nil
}

func (s ProcessSettings) SelectedInstallation() (NativeInstallation, error) {
	if s.Installation == nil {
		return NativeInstallation{}, fmt.Errorf("a native installation is required")
	}
	return *s.Installation, s.Installation.Validate()
}
