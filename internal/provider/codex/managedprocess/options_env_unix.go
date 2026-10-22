//go:build !windows

package managedprocess

import (
	"os"
	"sort"
	"strings"
)

func filterEnv(input []string) (envFilterResult, error) {
	allowed := map[string]bool{
		"PATH": true, "TMPDIR": true, "LANG": true, "LC_ALL": true, "LC_CTYPE": true,
		"SHELL": true, "USER": true, "LOGNAME": true, "TERM": true, "HOME": true,
		"SSH_AUTH_SOCK": true, "HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
		"http_proxy": true, "https_proxy": true, "no_proxy": true, "SSL_CERT_FILE": true,
		"SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true,
	}
	values := map[string]string{}
	dropped := map[string]bool{}
	for _, pair := range input {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" || strings.ContainsAny(key+value, "\x00\r\n") || !allowed[key] {
			dropped[envName(pair)] = true
			continue
		}
		if _, exists := values[key]; exists {
			dropped[key] = true
			continue
		}
		values[key] = value
	}
	synthesized := []string{}
	if values["PATH"] == "" {
		path := os.Getenv("PATH")
		if path == "" {
			path = "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
		}
		values["PATH"] = path
		synthesized = append(synthesized, "PATH")
	}
	keys := sortedKeys(values)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+values[key])
	}
	kept := append([]string(nil), keys...)
	droppedNames := sortedFlagKeys(dropped)
	return envFilterResult{env: out, keptNames: kept, droppedNames: droppedNames, synthesizedNames: synthesized}, nil
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
