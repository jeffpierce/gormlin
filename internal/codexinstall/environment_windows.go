//go:build windows

package codexinstall

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var windowsInstallerEnvNames = []string{
	"PATH", "USERPROFILE", "HOME", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE",
}

func installerEnvironment() (string, []string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", nil, errors.New("operator home unavailable")
	}
	values := currentEnvironment()
	values["USERPROFILE"], values["HOME"] = home, home
	if strings.TrimSpace(lookupEnvironment(values, "LOCALAPPDATA")) == "" {
		local, localErr := os.UserCacheDir()
		if localErr != nil || strings.TrimSpace(local) == "" {
			return "", nil, errors.New("operator local app data unavailable")
		}
		values["LOCALAPPDATA"] = local
	}
	if strings.TrimSpace(lookupEnvironment(values, "APPDATA")) == "" {
		values["APPDATA"] = filepath.Join(home, "AppData", "Roaming")
	}
	if strings.TrimSpace(lookupEnvironment(values, "PATH")) == "" {
		values["PATH"] = filepath.Join(os.Getenv("SystemRoot"), "System32") + ";" + os.Getenv("SystemRoot")
	}
	values["CODEX_NON_INTERACTIVE"] = "1"
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		if _, err := exec.LookPath("pwsh.exe"); err != nil {
			return "", nil, errors.New("PowerShell unavailable")
		}
	}
	return home, renderEnvironment(values, windowsInstallerEnvNames, "CODEX_NON_INTERACTIVE"), nil
}

func lookupEnvironment(values map[string]string, name string) string {
	for key, value := range values {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}
