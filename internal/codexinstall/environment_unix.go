//go:build unix

package codexinstall

import (
	"errors"
	"os"
	"strings"
)

var unixInstallerEnvNames = []string{
	"PATH", "TMPDIR", "TMP", "TEMP", "SHELL", "LANG", "LC_ALL", "LC_CTYPE",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS",
}

func installerEnvironment() (string, []string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", nil, errors.New("operator home unavailable")
	}
	values := currentEnvironment()
	values["HOME"] = home
	if strings.TrimSpace(values["PATH"]) == "" {
		values["PATH"] = "/usr/local/bin:/usr/bin:/bin"
	}
	values["CODEX_NON_INTERACTIVE"] = "1"
	return home, renderEnvironment(values, unixInstallerEnvNames, "HOME", "CODEX_NON_INTERACTIVE"), nil
}
