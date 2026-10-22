//go:build windows

package websearch

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// hostBraveKey reads at call time. A stale parent environment must not hide
// a key saved in the current Windows user's environment registry.
func hostBraveKey() string {
	if value := os.Getenv("BRAVE_API_KEY"); strings.TrimSpace(value) != "" {
		return value
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, err := key.GetStringValue("BRAVE_API_KEY")
	if err != nil {
		return ""
	}
	return value
}
