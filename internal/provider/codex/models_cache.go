package codex

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Codex's model/list carries no context window, but the app-server caches
// the ChatGPT model catalog in $CODEX_HOME/models_cache.json, including each
// model's context_window and the effective share Codex actually uses. That is
// the same number Codex later reports as modelContextWindow, so the meter and
// import budget agree with Codex before the first turn completes.
const (
	modelsCacheFile     = "models_cache.json"
	maxModelsCacheBytes = 8 << 20
)

type modelWindow struct {
	tokens int64
	source string
}

// managedModelWindow is the import budget's window for one dispatch. An
// unknown window falls back to the Codex default and says so in the source.
func managedModelWindow(home string, model string) (int64, string) {
	windows, cause := readModelWindows(home)
	if window, ok := windows[model]; ok {
		return window.tokens, window.source
	}
	if cause == "" {
		cause = "model_not_in_cache"
	}
	return 0, "default:" + cause
}

// readModelWindows returns effective windows by model slug from one managed
// home. A missing or unreadable cache is a named cause, never a guess.
func readModelWindows(home string) (map[string]modelWindow, string) {
	if home == "" {
		return nil, "home_unavailable"
	}
	file, err := os.Open(filepath.Join(home, modelsCacheFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "models_cache_absent"
	}
	if err != nil {
		return nil, "models_cache_unreadable"
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxModelsCacheBytes+1))
	if err != nil || len(raw) > maxModelsCacheBytes {
		return nil, "models_cache_unreadable"
	}
	var cache struct {
		Models []struct {
			Slug             string `json:"slug"`
			ContextWindow    *int64 `json:"context_window"`
			EffectivePercent *int64 `json:"effective_context_window_percent"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &cache) != nil {
		return nil, "models_cache_shape_invalid"
	}
	windows := map[string]modelWindow{}
	for _, model := range cache.Models {
		slug := strings.TrimSpace(model.Slug)
		if slug == "" || model.ContextWindow == nil || *model.ContextWindow <= 0 || *model.ContextWindow > 1<<26 {
			continue
		}
		window := modelWindow{tokens: *model.ContextWindow, source: "codex_models_cache"}
		if model.EffectivePercent != nil && *model.EffectivePercent > 0 && *model.EffectivePercent <= 100 {
			window.tokens = *model.ContextWindow * *model.EffectivePercent / 100
			window.source = "codex_models_cache_effective"
		}
		windows[slug] = window
	}
	if len(windows) == 0 {
		return nil, "models_cache_has_no_windows"
	}
	return windows, ""
}
