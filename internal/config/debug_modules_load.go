package config

import (
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// knownDebugModules is the saved debug list with every name this build does
// not register removed. Another build can have written the list: on
// 2026-11-10 macOS reopened an older Gormlin, which read "mcp.ms365" from
// settings written by a newer one and refused to start
// (ERR-CONFIG-INVALID, "Choose registered debug module names"). A debug
// selection must never decide whether the app starts. The --debug flag and
// live edits still reject an unknown name, because there the operator just
// typed it.
func knownDebugModules(names []string) []string {
	if len(names) == 1 && names[0] == "all" {
		return names
	}
	out := make([]string, 0, len(names))
	for _, value := range names {
		for _, name := range strings.Split(value, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, ok := seam.LookupModule(name); ok {
				out = append(out, name)
				continue
			}
			slog.Warn("config: saved debug module is unknown to this build and was dropped", "module", "config",
				"name", name, "effect", "its debug output is not enabled; the app starts")
		}
	}
	return out
}
