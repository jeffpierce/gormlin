package config

import (
	"encoding/json"
	"log/slog"
	"strings"
)

// The global cron master switch was deleted: an enabled schedule fires when
// due. Profiles written before that may still carry the key; it is ignored,
// named once per file, and the next settings.json write drops it.

// isObsoleteCronKey matches the old key in any spelling the bootstrap file accepted.
func isObsoleteCronKey(name string) bool {
	return strings.ToLower(strings.ReplaceAll(name, "_", "")) == "cronenabled"
}

func warnObsoleteCronKey(log *slog.Logger, file, key string) {
	log.Warn("obsolete configuration key ignored", "effect", "the key has no effect; the next settings write drops it", "module", "config", "file", file, "field", key,
		"cause", "the global cron scheduler switch was removed; this key no longer does anything. Pause a single schedule with enabled=false instead")
}

// warnObsoleteStoredCronKey names the old key in a saved settings.json section.
func warnObsoleteStoredCronKey(log *slog.Logger, raw []byte) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return
	}
	for key := range fields {
		if isObsoleteCronKey(key) {
			warnObsoleteCronKey(log, "settings.json", safeFieldName(key))
			return
		}
	}
}
