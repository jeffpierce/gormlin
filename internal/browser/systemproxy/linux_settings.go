package systemproxy

import "strings"

// environmentProxy reads the variables Chromium takes a proxy from on Linux.
func environmentProxy(get func(string) string) string {
	either := func(name string) string {
		if value := get(name); value != "" {
			return value
		}
		return get(strings.ToUpper(name))
	}
	if either("auto_proxy") != "" {
		return "script"
	}
	for _, name := range []string{"all_proxy", "http_proxy", "https_proxy", "ftp_proxy", "socks_server"} {
		if either(name) != "" {
			return "fixed"
		}
	}
	return ""
}

// kdeProxy reads ProxyType from KDE's kioslaverc: 1 fixed, 2 script, 3 found on
// the network, 4 from the environment.
func kdeProxy(settings string) string {
	for line := range strings.Lines(settings) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "ProxyType="); ok {
			return map[string]string{"1": "fixed", "2": "script", "3": "network"}[value]
		}
	}
	return ""
}
