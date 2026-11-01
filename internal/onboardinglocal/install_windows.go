//go:build windows

package onboardinglocal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type windowsInstaller struct{}

func newPlatformInstaller() platformInstaller { return windowsInstaller{} }

func (windowsInstaller) observe(_ context.Context, _ *Manager, _ *operation) installObservation {
	obs := installObservation{platform: "windows", state: "missing", available: true,
		effects: []string{"Download the official signed Ollama installer.", "Install Ollama in your Windows user account without administrator privileges.", "Start Ollama for this user and pull the configured embedding model."}}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		obs.state, obs.available, obs.cause = "unavailable", false, "install_location_unavailable"
		return obs
	}
	obs.appPath = existingExecutable(filepath.Join(local, "Programs", "Ollama", "ollama.exe"), filepath.Join(local, "Ollama", "ollama.exe"))
	if obs.appPath != "" {
		obs.state = "installed"
	}
	return obs
}

func (windowsInstaller) install(ctx context.Context, m *Manager, op *operation) error {
	staging, err := os.MkdirTemp("", "gormlin-ollama-*")
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	defer os.RemoveAll(staging)
	installer := filepath.Join(staging, "OllamaSetup.exe")
	if err := downloadFile(ctx, m.downloadClient, "https://ollama.com/download/OllamaSetup.exe", installer); err != nil {
		return err
	}
	if err := verifyOllamaSignature(ctx, m, op, installer); err != nil {
		return &Error{Cause: "installer_signature_invalid"}
	}
	if _, err := runOwnedCommand(ctx, m, op, installer, "/VERYSILENT", "/NORESTART", "/SUPPRESSMSGBOXES"); err != nil {
		return &Error{Cause: "installer_failed"}
	}
	return nil
}

func (windowsInstaller) start(ctx context.Context, m *Manager, op *operation, executable string) error {
	if !filepath.IsAbs(executable) || !strings.EqualFold(filepath.Base(executable), "ollama.exe") {
		return &Error{Cause: "install_launch_failed"}
	}
	if err := startOwnedCommand(ctx, m, op, executable, "serve"); err != nil {
		return &Error{Cause: "install_launch_failed"}
	}
	return nil
}

func verifyOllamaSignature(ctx context.Context, m *Manager, op *operation, path string) error {
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	quoted := strings.ReplaceAll(path, "'", "''")
	script := "$s=Get-AuthenticodeSignature -LiteralPath '" + quoted + "'; if ($s.Status -ne 'Valid' -or $s.SignerCertificate.Subject -notmatch 'O=Ollama Inc.') { exit 1 }"
	if _, err := runOwnedCommand(ctx, m, op, powershell, "-NoProfile", "-NonInteractive", "-Command", script); err != nil {
		return fmt.Errorf("installer signer did not validate")
	}
	return nil
}
