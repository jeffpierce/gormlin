package systemproxy

import "strings"

// parseScutil reads the output of macOS's `scutil --proxy`, one "Name : value"
// per line.
func parseScutil(out string) string {
	on := map[string]bool{}
	for line := range strings.Lines(out) {
		if name, value, ok := strings.Cut(line, " : "); ok {
			on[strings.TrimSpace(name)] = strings.TrimSpace(value) == "1"
		}
	}
	switch {
	case on["ProxyAutoConfigEnable"]:
		return "script"
	case on["HTTPEnable"], on["HTTPSEnable"], on["SOCKSEnable"]:
		return "fixed"
	case on["ProxyAutoDiscoveryEnable"]:
		return "network" // off unless somebody turned it on
	}
	return ""
}
