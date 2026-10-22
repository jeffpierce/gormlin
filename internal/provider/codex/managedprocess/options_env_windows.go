//go:build windows

package managedprocess

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows"
)

func filterEnv(input []string) (envFilterResult, error) {
	allowed := map[string]bool{
		"SYSTEMROOT": true, "WINDIR": true, "PATH": true, "PATHEXT": true, "COMSPEC": true,
		"TEMP": true, "TMP": true, "NUMBER_OF_PROCESSORS": true, "PROCESSOR_ARCHITECTURE": true,
		"HOME": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true, "USERNAME": true,
		"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true, "SSL_CERT_FILE": true,
		"SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true,
	}
	values := map[string]string{}
	dropped := map[string]bool{}
	for _, pair := range input {
		key, value, ok := strings.Cut(pair, "=")
		upper := strings.ToUpper(key)
		if !ok || key == "" || strings.ContainsAny(key+value, "\x00\r\n") || !allowed[upper] {
			dropped[envName(pair)] = true
			continue
		}
		if _, exists := values[upper]; exists {
			dropped[upper] = true
			continue
		}
		values[upper] = value
	}
	synthesized := []string{}
	root := values["SYSTEMROOT"]
	if root == "" || !filepath.IsAbs(root) || values["WINDIR"] == "" || !filepath.IsAbs(values["WINDIR"]) {
		if resolved, err := windows.GetWindowsDirectory(); err == nil && resolved != "" {
			root = resolved
			values["SYSTEMROOT"], values["WINDIR"] = root, root
			synthesized = append(synthesized, "SYSTEMROOT", "WINDIR")
		} else {
			return envFilterResult{}, failure("environment_incomplete")
		}
	}
	if values["PATH"] == "" {
		values["PATH"] = root + `\System32`
		synthesized = append(synthesized, "PATH")
	}
	if values["HOME"] == "" {
		values["HOME"] = values["USERPROFILE"]
		if values["HOME"] != "" {
			synthesized = append(synthesized, "HOME")
		}
	}
	if values["USERPROFILE"] == "" {
		values["USERPROFILE"] = values["HOME"]
		if values["USERPROFILE"] != "" {
			synthesized = append(synthesized, "USERPROFILE")
		}
	}
	if values["HOME"] == "" {
		if home, err := os.UserHomeDir(); err == nil {
			values["HOME"], values["USERPROFILE"] = home, home
			synthesized = append(synthesized, "HOME", "USERPROFILE")
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+values[key])
	}
	return envFilterResult{env: out, keptNames: keys, droppedNames: sortedFlagKeys(dropped), synthesizedNames: synthesized}, nil
}
